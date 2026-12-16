package mcpbridge

import (
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/core/execution"
)

// catalogSpec is a compact manifest entry. The catalog is declarative: every
// entry becomes a schema-validated Tool whose argv is fixed except for the
// validated target and optional literal options. Shell syntax is never
// interpreted; all invocations go through core/execution.Gateway.
type catalogSpec struct {
	name        string
	category    string
	risk        execution.Risk
	executable  string
	args        []string
	description string
}

func s(name, category string, risk execution.Risk, executable string, args ...string) catalogSpec {
	return catalogSpec{name: name, category: category, risk: risk, executable: executable, args: args}
}

func qCatalog() []catalogSpec {
	return []catalogSpec{
		// Recon and attack surface discovery (20)
		s("nmap_scan", "recon", execution.RiskLow, "nmap", "-sV", "-Pn"),
		s("masscan_scan", "recon", execution.RiskMedium, "masscan", "-p", "1-65535", "--rate", "1000"),
		s("rustscan_scan", "recon", execution.RiskLow, "rustscan", "-a"),
		s("zmap_scan", "recon", execution.RiskMedium, "zmap", "-p", "443"),
		s("naabu_scan", "recon", execution.RiskLow, "naabu", "-host"),
		s("dnsx_resolve", "recon", execution.RiskLow, "dnsx", "-resp", "-a", "-silent", "-d"),
		s("subfinder_enum", "recon", execution.RiskLow, "subfinder", "-all", "-silent", "-d"),
		s("amass_enum", "recon", execution.RiskLow, "amass", "enum", "-passive", "-d"),
		s("assetfinder_enum", "recon", execution.RiskLow, "assetfinder", "--subs-only"),
		s("knockpy_enum", "recon", execution.RiskLow, "knockpy", "-d"),
		s("theharvester_enum", "recon", execution.RiskLow, "theHarvester", "-d"),
		s("httpx_probe", "recon", execution.RiskLow, "httpx", "-silent", "-status-code", "-title", "-u"),
		s("httprobe_probe", "recon", execution.RiskLow, "httprobe"),
		s("katana_crawl", "recon", execution.RiskLow, "katana", "-silent", "-u"),
		s("gau_urls", "recon", execution.RiskLow, "gau", "--subs"),
		s("waybackurls_fetch", "recon", execution.RiskLow, "waybackurls"),
		s("hakrawler_crawl", "recon", execution.RiskLow, "hakrawler", "-plain"),
		s("gospider_crawl", "recon", execution.RiskLow, "gospider", "-s"),
		s("wafw00f_detect", "recon", execution.RiskLow, "wafw00f", "-a"),
		s("whatweb_fingerprint", "recon", execution.RiskLow, "whatweb", "--color=never", "-a", "1"),

		// Web and API testing (22)
		s("nuclei_scan", "web", execution.RiskMedium, "nuclei", "-silent", "-u"),
		s("nikto_scan", "web", execution.RiskMedium, "nikto", "-host"),
		s("dirsearch_scan", "web", execution.RiskMedium, "dirsearch", "-u"),
		s("gobuster_dir", "web", execution.RiskMedium, "gobuster", "dir", "-u"),
		s("ffuf_dir", "web", execution.RiskMedium, "ffuf", "-mc", "200,204,301,302,403", "-u"),
		s("feroxbuster_dir", "web", execution.RiskMedium, "feroxbuster", "-u"),
		s("wfuzz_fuzz", "web", execution.RiskMedium, "wfuzz", "-c", "-z", "list"),
		s("dalfox_scan", "web", execution.RiskHigh, "dalfox", "url"),
		s("xsstrike_scan", "web", execution.RiskHigh, "xsstrike", "--url"),
		s("sqlmap_scan", "web", execution.RiskHigh, "sqlmap", "-u", "--batch", "--random-agent"),
		s("sqlninja_scan", "web", execution.RiskHigh, "sqlninja", "-u"),
		s("commix_scan", "web", execution.RiskHigh, "commix", "--url"),
		s("tplmap_scan", "web", execution.RiskHigh, "tplmap", "-u"),
		s("ssrfmap_scan", "web", execution.RiskHigh, "ssrfmap", "-u"),
		s("qsreplace_scan", "web", execution.RiskLow, "qsreplace", "-a"),
		s("arjun_scan", "web", execution.RiskMedium, "arjun", "-u"),
		s("testssl_scan", "web", execution.RiskLow, "testssl.sh"),
		s("sslscan_scan", "web", execution.RiskLow, "sslscan"),
		s("wpscan_scan", "web", execution.RiskMedium, "wpscan", "--url"),
		s("joomscan_scan", "web", execution.RiskMedium, "joomscan", "-u"),
		s("droopescan_scan", "web", execution.RiskMedium, "droopescan", "scan", "drupal", "-u"),
		s("cmseek_scan", "web", execution.RiskLow, "cmseek", "-u"),

		// Network enumeration and authentication testing (15)
		s("massdns_resolve", "network", execution.RiskLow, "massdns", "-r", "resolvers.txt", "-t", "A"),
		s("dnsrecon_enum", "network", execution.RiskLow, "dnsrecon", "-d"),
		s("fierce_scan", "network", execution.RiskLow, "fierce", "--domain"),
		s("netexec_scan", "network", execution.RiskHigh, "nxc", "smb"),
		s("smbclient_enum", "network", execution.RiskMedium, "smbclient", "-L"),
		s("smbmap_enum", "network", execution.RiskMedium, "smbmap", "-H"),
		s("enum4linux_enum", "network", execution.RiskMedium, "enum4linux-ng", "-A"),
		s("rpcclient_enum", "network", execution.RiskMedium, "rpcclient", "-U", "", "-c", "enumdomusers"),
		s("ldapsearch_query", "network", execution.RiskMedium, "ldapsearch", "-x", "-H"),
		s("crackmapexec_scan", "network", execution.RiskHigh, "crackmapexec", "smb"),
		s("impacket_secretsdump", "network", execution.RiskHigh, "secretsdump.py"),
		s("impacket_psexec", "network", execution.RiskHigh, "psexec.py"),
		s("impacket_wmiexec", "network", execution.RiskHigh, "wmiexec.py"),
		s("impacket_smbexec", "network", execution.RiskHigh, "smbexec.py"),
		s("responder_scan", "network", execution.RiskHigh, "responder", "-I", "eth0"),

		// Active Directory and lateral movement (22)
		s("bloodhound_collect", "ad", execution.RiskHigh, "bloodhound-python", "-c", "All", "-d"),
		s("sharphound_collect", "ad", execution.RiskHigh, "SharpHound.exe", "-c", "All", "--domain"),
		s("adidnsdump_enum", "ad", execution.RiskMedium, "adidnsdump", "ldap"),
		s("certipy_find", "ad", execution.RiskMedium, "certipy", "find", "-u", "", "-dc-ip"),
		s("certipy_shadow", "ad", execution.RiskHigh, "certipy", "shadow", "auto", "-dc-ip"),
		s("certipy_auth", "ad", execution.RiskHigh, "certipy", "auth", "-pfx"),
		s("rubeus_list", "ad", execution.RiskHigh, "Rubeus.exe", "list"),
		s("rubeus_asreproast", "ad", execution.RiskHigh, "Rubeus.exe", "asreproast"),
		s("rubeus_kerberoast", "ad", execution.RiskHigh, "Rubeus.exe", "kerberoast"),
		s("rubeus_ptt", "ad", execution.RiskHigh, "Rubeus.exe", "ptt"),
		s("mimikatz_dump", "ad", execution.RiskCritical, "mimikatz.exe", "sekurlsa::logonpasswords"),
		s("secretsdump_run", "ad", execution.RiskHigh, "secretsdump.py"),
		s("psexec_run", "ad", execution.RiskHigh, "psexec.py"),
		s("wmiexec_run", "ad", execution.RiskHigh, "wmiexec.py"),
		s("smbexec_run", "ad", execution.RiskHigh, "smbexec.py"),
		s("atexec_run", "ad", execution.RiskHigh, "atexec.py"),
		s("dcomexec_run", "ad", execution.RiskHigh, "dcomexec.py"),
		s("evilwinrm_run", "ad", execution.RiskHigh, "evil-winrm", "-i"),
		s("crackmapexec_ldap", "ad", execution.RiskHigh, "crackmapexec", "ldap"),
		s("kerbrute_userenum", "ad", execution.RiskMedium, "kerbrute", "userenum", "-d"),
		s("getuserspns_run", "ad", execution.RiskHigh, "GetUserSPNs.py"),
		s("adstrike_enum", "ad", execution.RiskMedium, "adstrike", "enum"),

		// Cloud and containers (10)
		s("cloudfox_aws", "cloud", execution.RiskMedium, "cloudfox", "aws", "all-checks"),
		s("scoutsuite_scan", "cloud", execution.RiskMedium, "scout", "aws"),
		s("prowler_scan", "cloud", execution.RiskMedium, "prowler", "aws"),
		s("pacu_run", "cloud", execution.RiskHigh, "pacu", "--exec", "sysinfo"),
		s("trivy_scan", "cloud", execution.RiskLow, "trivy", "fs"),
		s("grype_scan", "cloud", execution.RiskLow, "grype"),
		s("syft_scan", "cloud", execution.RiskLow, "syft"),
		s("kube_hunter_scan", "cloud", execution.RiskMedium, "kube-hunter", "--remote"),
		s("kube_bench_scan", "cloud", execution.RiskLow, "kube-bench"),
		s("cloud_enum_scan", "cloud", execution.RiskLow, "cloud_enum", "-k"),

		// OSINT and people/asset correlation (12)
		s("theharvester_search", "osint", execution.RiskLow, "theHarvester", "-b", "all", "-d"),
		s("recon_ng_run", "osint", execution.RiskLow, "recon-ng", "-m", "recon/domains-hosts/hackertarget", "-x"),
		s("spiderfoot_scan", "osint", execution.RiskLow, "sf.py", "-s"),
		s("maltego_run", "osint", execution.RiskLow, "maltego"),
		s("shodan_query", "osint", execution.RiskLow, "shodan", "host"),
		s("censys_query", "osint", execution.RiskLow, "censys", "search"),
		s("fofa_query", "osint", execution.RiskLow, "fofa", "search"),
		s("hunter_query", "osint", execution.RiskLow, "hunter", "search"),
		s("ghunt_search", "osint", execution.RiskLow, "ghunt", "email"),
		s("holehe_check", "osint", execution.RiskLow, "holehe"),
		s("sherlock_search", "osint", execution.RiskLow, "sherlock"),
		s("maigret_search", "osint", execution.RiskLow, "maigret"),

		// Exploitation frameworks (12)
		s("metasploit_run", "exploit", execution.RiskCritical, "msfconsole", "-q", "-x"),
		s("searchsploit_query", "exploit", execution.RiskLow, "searchsploit"),
		s("msfconsole_run", "exploit", execution.RiskHigh, "msfconsole", "-x"),
		s("msfvenom_gen", "exploit", execution.RiskHigh, "msfvenom", "-p", "generic/shell_reverse_tcp", "--payload-options"),
		s("nishang_run", "exploit", execution.RiskHigh, "nishang", "Invoke-PowerShellTcp"),
		s("powersploit_run", "exploit", execution.RiskHigh, "powersploit", "Invoke-Mimikatz"),
		s("beef_scan", "exploit", execution.RiskHigh, "beef", "scan"),
		s("cobaltstrike_stub", "c2", execution.RiskCritical, "cobaltstrike", "--help"),
		s("sliver_stub", "c2", execution.RiskHigh, "sliver-client", "--help"),
		s("havoc_stub", "c2", execution.RiskHigh, "havoc-client", "--help"),
		s("emp3r0r_stub", "c2", execution.RiskHigh, "emp3r0r", "--help"),
		s("exploitdb_query", "exploit", execution.RiskLow, "exploitdb", "search"),

		// Fuzzing, binary and instrumentation (10)
		s("afl_fuzz_run", "fuzz", execution.RiskMedium, "afl-fuzz", "-i", "in", "-o", "out"),
		s("honggfuzz_run", "fuzz", execution.RiskMedium, "honggfuzz", "-i", "in"),
		s("radamsa_gen", "fuzz", execution.RiskLow, "radamsa"),
		s("boofuzz_run", "fuzz", execution.RiskMedium, "boofuzz", "--target"),
		s("checksec_check", "binary", execution.RiskLow, "checksec", "--file"),
		s("ropper_check", "binary", execution.RiskLow, "ropper", "--file"),
		s("pwndbg_check", "binary", execution.RiskLow, "pwndbg", "--file"),
		s("gdb_run", "binary", execution.RiskLow, "gdb", "-batch"),
		s("objdump_run", "binary", execution.RiskLow, "objdump", "-d"),
		s("strings_run", "binary", execution.RiskLow, "strings"),

		// Forensics and steganography (10)
		s("binwalk_extract", "forensics", execution.RiskLow, "binwalk", "-e"),
		s("foremost_extract", "forensics", execution.RiskLow, "foremost", "-i"),
		s("volatility_run", "forensics", execution.RiskLow, "volatility3", "-f"),
		s("autopsy_run", "forensics", execution.RiskLow, "autopsy"),
		s("sleuthkit_run", "forensics", execution.RiskLow, "fls", "-r"),
		s("exiftool_check", "forensics", execution.RiskLow, "exiftool"),
		s("steghide_check", "forensics", execution.RiskLow, "steghide", "info"),
		s("zsteg_check", "forensics", execution.RiskLow, "zsteg"),
		s("pareidoscope_check", "forensics", execution.RiskLow, "crc32"),
		s("bulk_extractor_run", "forensics", execution.RiskLow, "bulk_extractor", "-o", "extract"),

		// Wireless and proximity (8)
		s("aircrack_ng_run", "wireless", execution.RiskHigh, "aircrack-ng"),
		s("airodump_ng_run", "wireless", execution.RiskMedium, "airodump-ng"),
		s("aireplay_ng_run", "wireless", execution.RiskHigh, "aireplay-ng"),
		s("kismet_run", "wireless", execution.RiskLow, "kismet"),
		s("hcxdumptool_run", "wireless", execution.RiskHigh, "hcxdumptool", "-i", "wlan0", "-o", "capture.pcapng"),
		s("hcxpcapngtool_run", "wireless", execution.RiskLow, "hcxpcapngtool"),
		s("bettercap_run", "wireless", execution.RiskHigh, "bettercap", "-iface", "eth0"),
		s("reaver_run", "wireless", execution.RiskHigh, "reaver", "-i", "wlan0"),

		// Reverse engineering and mobile (10)
		s("ghidra_run", "reverse", execution.RiskLow, "ghidra", "analyzeHeadless"),
		s("radare2_analyze", "reverse", execution.RiskLow, "r2", "-A"),
		s("rizin_analyze", "reverse", execution.RiskLow, "rizin", "-A"),
		s("jadx_decompile", "reverse", execution.RiskLow, "jadx", "-d", "out"),
		s("apktool_decode", "reverse", execution.RiskLow, "apktool", "d"),
		s("ilspy_decompile", "reverse", execution.RiskLow, "ilspycmd"),
		s("dnspy_run", "reverse", execution.RiskLow, "dnSpy"),
		s("objdump_disasm", "reverse", execution.RiskLow, "objdump", "-D"),
		s("pefile_check", "reverse", execution.RiskLow, "pefile-check"),
		s("yara_scan", "reverse", execution.RiskLow, "yara", "-r"),

		// Social engineering simulation (8)
		s("gophish_run", "social", execution.RiskHigh, "gophish", "--config", "config.json"),
		s("mailsniper_run", "social", execution.RiskHigh, "MailSniper.ps1", "Get-GlobalAddressList"),
		s("evilginx_run", "social", execution.RiskHigh, "evilginx2", "-p", "443"),
		s("set_run", "social", execution.RiskHigh, "setoolkit"),
		s("wifiphisher_run", "social", execution.RiskHigh, "wifiphisher"),
		s("smishing_stub", "social", execution.RiskHigh, "smishing", "--dry-run"),
		s("vishing_stub", "social", execution.RiskHigh, "vishing", "--dry-run"),
		s("osintgram_search", "social", execution.RiskLow, "osintgram"),

		// Cryptography and token analysis (8)
		s("hashcat_run", "crypto", execution.RiskHigh, "hashcat", "-m", "0"),
		s("john_run", "crypto", execution.RiskHigh, "john", "--format=raw-md5"),
		s("openssl_check", "crypto", execution.RiskLow, "openssl", "s_client", "-connect"),
		s("gpg_check", "crypto", execution.RiskLow, "gpg", "--list-packets"),
		s("steghide_scan", "crypto", execution.RiskLow, "steghide", "extract"),
		s("cipher_scan", "crypto", execution.RiskLow, "cipherscan"),
		s("jwt_tool_run", "crypto", execution.RiskMedium, "jwt_tool"),
		s("rsa_ctf_tool_run", "crypto", execution.RiskLow, "RsaCtfTool", "--publickey"),

		// Miscellaneous verification tools (10)
		s("dirb_scan", "web", execution.RiskMedium, "dirb"),
		s("wapiti_scan", "web", execution.RiskMedium, "wapiti", "-u"),
		s("arachni_scan", "web", execution.RiskMedium, "arachni", "--scan-only"),
		s("skipfish_scan", "web", execution.RiskMedium, "skipfish", "-o", "skipfish-out"),
		s("dirbuster_stub", "web", execution.RiskMedium, "dirbuster", "--url"),
		s("ffuf_vhost", "recon", execution.RiskMedium, "ffuf", "-H", "Host: FUZZ", "-u"),
		s("feroxbuster_scan", "web", execution.RiskMedium, "feroxbuster", "-u"),
		s("nikto_ssl_scan", "web", execution.RiskMedium, "nikto", "-ssl", "-host"),
		s("nuclei_tag_scan", "web", execution.RiskMedium, "nuclei", "-tags", "cve", "-u"),
		s("whatweb_aggressive", "recon", execution.RiskMedium, "whatweb", "-a", "3"),

		// High-signal modern scanners and secret/code analysis (5)
		s("linkfinder_run", "web", execution.RiskLow, "linkfinder", "-o", "cli", "-i"),
		s("gitleaks_scan", "exploit", execution.RiskLow, "gitleaks", "detect", "--source"),
		s("trufflehog_scan", "exploit", execution.RiskLow, "trufflehog", "filesystem", "--no-update"),
		s("semgrep_scan", "exploit", execution.RiskLow, "semgrep", "scan", "--quiet"),
		s("checkov_scan", "cloud", execution.RiskLow, "checkov", "-d"),
	}
}

// CatalogConfig returns the full built-in manifest catalogue. It is kept
// separate from DefaultConfig so existing installations that rely on the small
// default registry remain backward compatible.
func CatalogConfig() Config {
	specs := qCatalog()
	tools := make([]Tool, 0, len(specs))
	for _, spec := range specs {
		desc := spec.description
		if desc == "" {
			desc = fmt.Sprintf("Run %s (%s) against a validated target; argv is fixed by the manifest.", spec.name, spec.category)
		}
		args := append([]string(nil), spec.args...)
		args = append(args, "{{target}}", "{{options}}")
		meta := metadataFor(spec.name, spec.category, spec.executable)
		tools = append(tools, Tool{
			Name:        spec.name,
			Description: desc,
			Category:    spec.category,
			Risk:        spec.risk,
			TargetParam: "target",
			Module:      meta.module,
			Homepage:    meta.homepage,
			Tags:        meta.tags,
			Featured:    meta.featured,
			Command:     CommandTemplate{Executable: spec.executable, Args: args, TimeoutSeconds: 600},
			InputSchema: Schema{
				Type: "object",
				Properties: map[string]Property{
					"target":  {Type: "string", Description: "Scope-validated target hostname, IP, URL or file label."},
					"options": {Type: "array", Description: "Optional literal extra arguments from an allowlisted operator profile.", Items: &Property{Type: "string"}},
				},
				Required: []string{"target"},
			},
		})
	}
	return Config{ServerName: "qisha-mcp-bridge", Tools: tools}
}

// CatalogRegistry builds a registry containing the full tool catalog.
func CatalogRegistry() (*Registry, error) {
	cfg := CatalogConfig()
	reg := NewRegistry(cfg.ServerName)
	for _, tool := range cfg.Tools {
		if err := reg.Register(tool); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// CatalogSize reports the number of tools in the built-in catalog.
func CatalogSize() int {
	seen := make(map[string]bool)
	for _, spec := range qCatalog() {
		if strings.TrimSpace(spec.name) != "" {
			seen[spec.name] = true
		}
	}
	return len(seen)
}
