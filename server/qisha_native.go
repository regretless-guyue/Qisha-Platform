package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
)

const nativeExecutable = "qisha-native"

// registerQishaNativeTools adds dependency-free recon primitives that work on
// a stock host even when ProjectDiscovery/Nmap binaries are not installed.
// They execute in-process through the same policy, risk and evidence gateway
// as every other catalogue tool.
func registerQishaNativeTools(reg *mcpbridge.Registry) error {
	for _, tool := range nativeToolDefinitions() {
		if _, exists := reg.Get(tool.Name); exists {
			continue
		}
		if err := reg.Register(tool); err != nil {
			return err
		}
	}
	return nil
}

func nativeToolDefinitions() []mcpbridge.Tool {
	options := mcpbridge.Property{Type: "array", Description: "Optional literal flags, e.g. --ports=80,443.", Items: &mcpbridge.Property{Type: "string"}}
	target := func(desc string) mcpbridge.Property {
		return mcpbridge.Property{Type: "string", Description: desc}
	}
	mk := func(name, category string, risk execution.Risk, desc string, targetDesc string, timeout int) mcpbridge.Tool {
		return mcpbridge.Tool{
			Name:        name,
			Description: desc,
			Category:    category,
			Risk:        risk,
			TargetParam: "target",
			Command: mcpbridge.CommandTemplate{
				Executable:     nativeExecutable,
				Args:           []string{name, "{{target}}", "{{options}}"},
				TimeoutSeconds: timeout,
			},
			InputSchema: mcpbridge.Schema{
				Type: "object",
				Properties: map[string]mcpbridge.Property{
					"target":  target(targetDesc),
					"options": options,
				},
				Required: []string{"target"},
			},
			Module:   "Qisha Native",
			Featured: true,
			Tags:     []string{"builtin", "no-install"},
		}
	}
	return []mcpbridge.Tool{
		mk("native_dns_lookup", "recon", execution.RiskLow,
			"Built-in DNS resolver: A/AAAA/CNAME/MX/NS/TXT records. Options: --type=A|AAAA|MX|NS|TXT|CNAME, --server=8.8.8.8.",
			"Domain name to resolve.", 30),
		mk("native_tcp_scan", "recon", execution.RiskLow,
			"Built-in concurrent TCP connect port scan with optional banner grab. Options: --ports=22,80,443,8000-8010, --timeout=600ms, --concurrency=100, --banner.",
			"Hostname or IP to scan.", 180),
		mk("native_http_probe", "recon", execution.RiskLow,
			"Built-in HTTP(S) probe: status, headers, cookies, title, redirects, security headers and TLS certificate. Options: --timeout=10s, --insecure, --no-redirect, --method=GET|HEAD.",
			"URL or host to probe (http:// is assumed when scheme is omitted).", 60),
		mk("native_tls_inspect", "web", execution.RiskLow,
			"Built-in TLS inspector: negotiated version/cipher and certificate chain (subject, issuer, SANs, expiry). Options: --port=443, --servername=example.com, --timeout=8s.",
			"Hostname or host:port.", 30),
		mk("native_whois", "osint", execution.RiskLow,
			"Built-in WHOIS lookup with IANA referral handling. Options: --server=whois.example.com, --timeout=15s.",
			"Domain or IP address to query.", 40),
		mk("native_jwt_inspect", "crypto", execution.RiskMedium,
			"Built-in offline JWT inspector: header, claims, timestamps and weak-algorithm checks without sending the token anywhere. Options: --raw.",
			"JWT string (optionally prefixed with Bearer).", 15),
	}
}

// nativeExecutor dispatches in-process Qisha Native tools. It is a distinct
// executor so the local process path remains limited to explicit binary tools.
type nativeExecutor struct{}

func (nativeExecutor) Execute(ctx context.Context, req execution.Request) (execution.Result, error) {
	toolName, _ := req.Metadata["mcp_tool"]
	if toolName == "" && len(req.Args) > 0 {
		toolName = req.Args[0]
	}
	target := strings.TrimSpace(req.Target)
	opts := req.Args
	if len(req.Args) > 0 && strings.HasPrefix(req.Args[0], "native_") {
		// Bridge argv: [tool name, target, options...].
		if toolName == "" {
			toolName = req.Args[0]
		}
		if len(req.Args) > 1 && strings.TrimSpace(req.Args[1]) != "" {
			target = strings.TrimSpace(req.Args[1])
		}
		opts = req.Args[2:]
	}
	if toolName == "" || target == "" {
		return execution.Result{}, errors.New("native tool name and target are required")
	}
	started := time.Now()
	raw, opErr := runNativeTool(ctx, toolName, target, opts)
	res := execution.Result{Output: string(raw), Duration: time.Since(started)}
	if opErr != nil {
		res.ExitCode = 1
		if res.Output == "" {
			res.Output = opErr.Error()
		}
		return res, nil
	}
	return res, nil
}

func runNativeTool(ctx context.Context, name, target string, opts []string) ([]byte, error) {
	o := parseNativeOptions(opts)
	switch name {
	case "native_dns_lookup":
		return nativeDNS(ctx, target, o)
	case "native_tcp_scan":
		return nativeTCPScan(ctx, target, o)
	case "native_http_probe":
		return nativeHTTPProbe(ctx, target, o)
	case "native_tls_inspect":
		return nativeTLSInspect(ctx, target, o)
	case "native_whois":
		return nativeWhois(ctx, target, o)
	case "native_jwt_inspect":
		return nativeJWTInspect(target)
	default:
		return nil, fmt.Errorf("unknown native tool %q", name)
	}
}

func parseNativeOptions(opts []string) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(opts); i++ {
		arg := strings.TrimSpace(opts[i])
		if !strings.HasPrefix(arg, "--") {
			continue
		}
		arg = strings.TrimPrefix(arg, "--")
		if key, val, ok := strings.Cut(arg, "="); ok {
			out[strings.ToLower(key)] = val
			continue
		}
		if i+1 < len(opts) && !strings.HasPrefix(opts[i+1], "--") {
			out[strings.ToLower(arg)] = opts[i+1]
			i++
		} else {
			out[strings.ToLower(arg)] = "true"
		}
	}
	return out
}

func nativeJSON(v any) ([]byte, error) {
	return json.MarshalIndent(v, "", "  ")
}

func nativeDuration(o map[string]string, key string, def time.Duration) time.Duration {
	if raw := strings.TrimSpace(o[key]); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return time.Duration(n) * time.Second
		}
	}
	return def
}

func nativeInt(o map[string]string, key string, def, min, max int) int {
	raw := strings.TrimSpace(o[key])
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	if n < min {
		n = min
	}
	if n > max {
		n = max
	}
	return n
}

func nativeDNS(ctx context.Context, target string, o map[string]string) ([]byte, error) {
	domain := strings.TrimSpace(target)
	if domain == "" {
		return nil, errors.New("domain is required")
	}
	resolver := net.DefaultResolver
	if server := strings.TrimSpace(o["server"]); server != "" {
		if _, _, err := net.SplitHostPort(server); err != nil {
			server = net.JoinHostPort(server, "53")
		}
		d := &net.Dialer{Timeout: 4 * time.Second}
		resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return d.DialContext(ctx, "udp", server)
			},
		}
	}
	recType := strings.ToUpper(strings.TrimSpace(o["type"]))
	queryCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result := map[string]any{"target": domain, "server": o["server"], "type": recType}
	var firstErr error
	setErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	want := func(kind string) bool {
		return recType == "" || recType == "ALL" || recType == kind
	}
	if want("A") || want("AAAA") {
		ips, err := resolver.LookupIP(queryCtx, "ip", domain)
		if err != nil {
			setErr(err)
		}
		var a, aaaa []string
		for _, ip := range ips {
			if ip.To4() != nil {
				a = append(a, ip.String())
			} else {
				aaaa = append(aaaa, ip.String())
			}
		}
		if want("A") {
			result["A"] = a
		}
		if want("AAAA") {
			result["AAAA"] = aaaa
		}
	}
	if want("CNAME") {
		if cname, err := resolver.LookupCNAME(queryCtx, domain); err != nil {
			setErr(err)
		} else {
			result["CNAME"] = strings.TrimSuffix(cname, ".")
		}
	}
	if want("MX") {
		if mx, err := resolver.LookupMX(queryCtx, domain); err != nil {
			setErr(err)
		} else {
			rows := make([]string, 0, len(mx))
			for _, m := range mx {
				rows = append(rows, fmt.Sprintf("%d %s", m.Pref, strings.TrimSuffix(m.Host, ".")))
			}
			sort.Strings(rows)
			result["MX"] = rows
		}
	}
	if want("NS") {
		if ns, err := resolver.LookupNS(queryCtx, domain); err != nil {
			setErr(err)
		} else {
			rows := make([]string, 0, len(ns))
			for _, n := range ns {
				rows = append(rows, strings.TrimSuffix(n.Host, "."))
			}
			sort.Strings(rows)
			result["NS"] = rows
		}
	}
	if want("TXT") {
		if txt, err := resolver.LookupTXT(queryCtx, domain); err != nil {
			setErr(err)
		} else {
			result["TXT"] = txt
		}
	}
	if firstErr != nil {
		result["error"] = firstErr.Error()
	}
	return nativeJSON(result)
}

func defaultScanPorts() []int {
	return []int{21, 22, 23, 25, 53, 80, 110, 111, 135, 139, 143, 443, 445, 1433, 1521, 2049, 2375, 3000, 3306, 3389, 5432, 5900, 6379, 8000, 8080, 8443, 8888, 9000, 9200, 11211, 27017}
}

func parsePortList(spec string) ([]int, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return defaultScanPorts(), nil
	}
	seen := map[int]bool{}
	var ports []int
	for _, piece := range strings.Split(spec, ",") {
		piece = strings.TrimSpace(piece)
		if piece == "" {
			continue
		}
		if strings.Contains(piece, "-") {
			parts := strings.SplitN(piece, "-", 2)
			start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			if err1 != nil || err2 != nil || start < 1 || end > 65535 || start > end {
				return nil, fmt.Errorf("invalid port range %q", piece)
			}
			for p := start; p <= end; p++ {
				if !seen[p] {
					seen[p] = true
					ports = append(ports, p)
				}
			}
			continue
		}
		p, err := strconv.Atoi(piece)
		if err != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("invalid port %q", piece)
		}
		if !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	if len(ports) == 0 {
		return nil, errors.New("no ports selected")
	}
	if len(ports) > 65535 {
		return nil, errors.New("too many ports")
	}
	sort.Ints(ports)
	return ports, nil
}

func nativeTCPScan(ctx context.Context, target string, o map[string]string) ([]byte, error) {
	host := strings.TrimSpace(target)
	if strings.Contains(host, "://") {
		if u, err := url.Parse(host); err == nil && u.Hostname() != "" {
			host = u.Hostname()
		}
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return nil, errors.New("host is required")
	}
	ports, err := parsePortList(o["ports"])
	if err != nil {
		return nil, err
	}
	timeout := nativeDuration(o, "timeout", 600*time.Millisecond)
	if timeout > 10*time.Second {
		timeout = 10 * time.Second
	}
	workers := nativeInt(o, "concurrency", 100, 1, 512)
	banner := o["banner"] == "true" || o["banner"] == "1" || o["banner"] == "yes"

	type openPort struct {
		Port   int    `json:"port"`
		Banner string `json:"banner,omitempty"`
	}
	var mu sync.Mutex
	var open []openPort
	jobs := make(chan int)
	var wg sync.WaitGroup
	scanCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for port := range jobs {
				if scanCtx.Err() != nil {
					return
				}
				addr := net.JoinHostPort(host, strconv.Itoa(port))
				d := net.Dialer{Timeout: timeout}
				conn, derr := d.DialContext(scanCtx, "tcp", addr)
				if derr != nil {
					continue
				}
				entry := openPort{Port: port}
				if banner {
					_ = conn.SetReadDeadline(time.Now().Add(180 * time.Millisecond))
					buf := make([]byte, 256)
					n, _ := conn.Read(buf)
					if n > 0 {
						entry.Banner = strings.TrimSpace(strings.ToValidUTF8(string(buf[:n]), ""))
					}
				}
				_ = conn.Close()
				mu.Lock()
				open = append(open, entry)
				mu.Unlock()
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, p := range ports {
			select {
			case jobs <- p:
			case <-scanCtx.Done():
				return
			}
		}
	}()
	wg.Wait()
	sort.Slice(open, func(i, j int) bool { return open[i].Port < open[j].Port })
	return nativeJSON(map[string]any{
		"target":       host,
		"ports_tested": len(ports),
		"open_ports":   open,
	})
}

var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func nativeHTTPProbe(ctx context.Context, target string, o map[string]string) ([]byte, error) {
	rawURL := strings.TrimSpace(target)
	if rawURL == "" {
		return nil, errors.New("URL is required")
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	timeout := nativeDuration(o, "timeout", 10*time.Second)
	if timeout > 60*time.Second {
		timeout = 60 * time.Second
	}
	method := strings.ToUpper(strings.TrimSpace(o["method"]))
	if method != "HEAD" {
		method = "GET"
	}
	tr := &http.Transport{
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: o["insecure"] == "true" || o["insecure"] == "1"}, //nolint:gosec
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
	}
	var redirects []string
	client := &http.Client{Transport: tr, Timeout: timeout}
	if o["no-redirect"] == "true" || o["no-redirect"] == "1" {
		client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	} else {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			redirects = append(redirects, req.URL.String())
			if len(via) >= 8 {
				return errors.New("stopped after 8 redirects")
			}
			return nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Qisha-Native/1.0")
	if raw := strings.TrimSpace(o["header"]); raw != "" {
		if k, v, ok := strings.Cut(raw, ":"); ok {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nativeJSON(map[string]any{"target": rawURL, "error": err.Error(), "duration_ms": time.Since(started).Milliseconds()})
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	var title string
	if m := titleRe.FindSubmatch(body); len(m) == 2 {
		title = strings.Join(strings.Fields(string(m[1])), " ")
	}
	headers := map[string]string{}
	for k, vals := range resp.Header {
		headers[k] = strings.Join(vals, ", ")
	}
	hasHeader := func(name string) bool { return resp.Header.Get(name) != "" }
	security := map[string]bool{
		"strict-transport-security": hasHeader("Strict-Transport-Security"),
		"content-security-policy":   hasHeader("Content-Security-Policy"),
		"x-frame-options":           hasHeader("X-Frame-Options"),
		"x-content-type-options":    hasHeader("X-Content-Type-Options"),
		"referrer-policy":           hasHeader("Referrer-Policy"),
		"permissions-policy":        hasHeader("Permissions-Policy"),
	}
	var cookies []map[string]any
	for _, c := range resp.Cookies() {
		cookies = append(cookies, map[string]any{
			"name": c.Name, "domain": c.Domain, "path": c.Path,
			"secure": c.Secure, "http_only": c.HttpOnly, "same_site": c.SameSite,
		})
	}
	out := map[string]any{
		"target":           rawURL,
		"final_url":        resp.Request.URL.String(),
		"status":           resp.StatusCode,
		"duration_ms":      time.Since(started).Milliseconds(),
		"title":            title,
		"server":           resp.Header.Get("Server"),
		"content_type":     resp.Header.Get("Content-Type"),
		"content_length":   len(body),
		"headers":          headers,
		"cookies":          cookies,
		"security_headers": security,
		"redirects":        redirects,
	}
	if len(body) > 0 && method == "GET" && !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "image/") {
		preview := len(body)
		if preview > 24<<10 {
			preview = 24 << 10
		}
		out["body_preview"] = string(body[:preview])
	}
	if resp.TLS != nil {
		state := resp.TLS
		var certs []map[string]any
		for i, c := range state.PeerCertificates {
			if i >= 4 {
				break
			}
			certs = append(certs, nativeCertSummary(c))
		}
		out["tls"] = map[string]any{
			"version":      nativeTLSVersion(state.Version),
			"cipher":       tls.CipherSuiteName(state.CipherSuite),
			"server_name":  state.ServerName,
			"certificates": certs,
		}
	}
	return nativeJSON(out)
}

func nativeTLSVersion(v uint16) string {
	switch v {
	case tls.VersionTLS10:
		return "TLS1.0"
	case tls.VersionTLS11:
		return "TLS1.1"
	case tls.VersionTLS12:
		return "TLS1.2"
	case tls.VersionTLS13:
		return "TLS1.3"
	default:
		return fmt.Sprintf("0x%04x", v)
	}
}

func nativeCertSummary(c *x509.Certificate) map[string]any {
	days := int(time.Until(c.NotAfter).Hours() / 24)
	return map[string]any{
		"subject":             c.Subject.String(),
		"issuer":              c.Issuer.String(),
		"serial":              c.SerialNumber.Text(16),
		"not_before":          c.NotBefore.UTC().Format(time.RFC3339),
		"not_after":           c.NotAfter.UTC().Format(time.RFC3339),
		"days_remaining":      days,
		"dns_names":           c.DNSNames,
		"ip_addresses":        nativeIPStrings(c.IPAddresses),
		"signature_algorithm": c.SignatureAlgorithm.String(),
		"is_ca":               c.IsCA,
	}
}

func nativeIPStrings(ips []net.IP) []string {
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return out
}

func nativeTLSInspect(ctx context.Context, target string, o map[string]string) ([]byte, error) {
	host := strings.TrimSpace(target)
	if strings.Contains(host, "://") {
		if u, err := url.Parse(host); err == nil {
			host = u.Hostname()
		}
	}
	port := strings.TrimSpace(o["port"])
	if h, p, err := net.SplitHostPort(host); err == nil {
		host, port = h, p
	}
	if port == "" {
		port = "443"
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return nil, errors.New("host is required")
	}
	serverName := strings.TrimSpace(o["servername"])
	if serverName == "" {
		if net.ParseIP(host) == nil {
			serverName = host
		}
	}
	timeout := nativeDuration(o, "timeout", 8*time.Second)
	if timeout > 30*time.Second {
		timeout = 30 * time.Second
	}
	cfg := &tls.Config{InsecureSkipVerify: true, ServerName: serverName} //nolint:gosec
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(host, port), cfg)
	if err != nil {
		return nativeJSON(map[string]any{"target": host, "port": port, "error": err.Error()})
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	state := conn.ConnectionState()
	certs := make([]map[string]any, 0, len(state.PeerCertificates))
	for i, cert := range state.PeerCertificates {
		if i >= 6 {
			break
		}
		entry := nativeCertSummary(cert)
		entry["chain_index"] = i
		certs = append(certs, entry)
	}
	return nativeJSON(map[string]any{
		"target":            host,
		"port":              port,
		"server_name":       state.ServerName,
		"tls_version":       nativeTLSVersion(state.Version),
		"cipher_suite":      tls.CipherSuiteName(state.CipherSuite),
		"certificate_count": len(state.PeerCertificates),
		"certificates":      certs,
	})
}

func nativeWhois(ctx context.Context, target string, o map[string]string) ([]byte, error) {
	query := strings.TrimSpace(target)
	if query == "" {
		return nil, errors.New("query is required")
	}
	timeout := nativeDuration(o, "timeout", 15*time.Second)
	if timeout > 45*time.Second {
		timeout = 45 * time.Second
	}
	server := strings.TrimSpace(o["server"])
	if server == "" {
		server = "whois.iana.org"
	}
	first, err := nativeWhoisQuery(ctx, server, query, timeout)
	result := map[string]any{"target": query, "server": server}
	if err != nil {
		result["error"] = err.Error()
	} else {
		result["raw"] = first
	}
	if err == nil {
		if referral := whoisReferral(first); referral != "" && !strings.EqualFold(referral, server) {
			ref, rerr := nativeWhoisQuery(ctx, referral, query, timeout)
			if rerr != nil {
				result["referral"] = referral
				result["referral_error"] = rerr.Error()
			} else {
				result["referral"] = referral
				result["raw"] = ref
				result["first_server"] = first
			}
		}
	}
	return nativeJSON(result)
}

func nativeWhoisQuery(ctx context.Context, server, query string, timeout time.Duration) (string, error) {
	server = strings.TrimSpace(server)
	if h, p, err := net.SplitHostPort(server); err == nil {
		server = net.JoinHostPort(h, p)
	} else {
		server = net.JoinHostPort(server, "43")
	}
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", server)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := io.WriteString(conn, query+"\r\n"); err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(conn, 512<<10))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func whoisReferral(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(line), "refer:") {
			return strings.TrimSpace(line[len("refer:"):])
		}
		if strings.HasPrefix(strings.ToLower(line), "whois:") {
			return strings.TrimSpace(line[len("whois:"):])
		}
	}
	return ""
}

func decodeJWTPart(part string) (map[string]any, error) {
	part = strings.TrimSpace(part)
	part = strings.TrimRight(part, "=")
	data, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func nativeJWTInspect(target string) ([]byte, error) {
	token := strings.TrimSpace(target)
	if strings.HasPrefix(strings.ToLower(token), "bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("JWT must have 3 dot-separated parts, got %d", len(parts))
	}
	header, err := decodeJWTPart(parts[0])
	if err != nil {
		return nil, fmt.Errorf("decode JWT header: %w", err)
	}
	payload, err := decodeJWTPart(parts[1])
	if err != nil {
		return nil, fmt.Errorf("decode JWT payload: %w", err)
	}
	alg, _ := header["alg"].(string)
	flags := []string{}
	upperAlg := strings.ToUpper(alg)
	if alg == "" || upperAlg == "NONE" {
		flags = append(flags, "CRITICAL: alg=none/empty is accepted only if the verifier is broken")
	}
	if strings.HasPrefix(upperAlg, "HS") {
		flags = append(flags, "HS* uses a shared secret; test weak/default keys only on your own fixture")
	}
	if strings.TrimSpace(parts[2]) == "" {
		flags = append(flags, "CRITICAL: empty signature")
	}
	if _, ok := payload["exp"]; !ok {
		flags = append(flags, "No exp claim: token may never expire")
	}
	timestamps := map[string]any{}
	for _, key := range []string{"exp", "iat", "nbf"} {
		if v, ok := payload[key].(float64); ok {
			t := time.Unix(int64(v), 0).UTC()
			timestamps[key] = t.Format(time.RFC3339)
			if key == "exp" && time.Now().After(t) {
				flags = append(flags, "Token is expired")
			}
		}
	}
	return nativeJSON(map[string]any{
		"header":          header,
		"payload":         payload,
		"signature_bytes": len(parts[2]),
		"algorithm":       alg,
		"timestamps":      timestamps,
		"flags":           flags,
		"note":            "Offline decode only; signature was not verified.",
	})
}
