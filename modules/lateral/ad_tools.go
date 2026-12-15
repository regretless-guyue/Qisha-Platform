package lateral

import (
	"fmt"
	"os"
	"strings"

	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
)

// ADTool describes one Active Directory capability exposed through the Qisha
// MCP bridge. Tools are declarative and adapter-driven: Qisha never builds a
// shell string, and credentials are always resolved at execution time from the
// shared session state or the host adapter environment.
type ADTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Stage       string         `json:"stage"`
	Risk        execution.Risk `json:"risk"`
}

// ADStages follows the AdStrike lifecycle: enumerate, access, lateral, persist,
// report. Every stage shares the same session state.
const (
	ADStageEnumerate = "enumeration"
	ADStageAccess    = "credential_access"
	ADStageLateral   = "lateral"
	ADStagePersist   = "persistence"
	ADStageReport    = "report"
)

// ADTools is the 53-tool AdStrike-inspired manifest. Names are stable MCP tool
// names (prefixed ad.); all are target-scoped and schema-described.
var ADTools = []ADTool{
	{"ad.domain.enum", "Enumerate domains and domain controllers.", ADStageEnumerate, execution.RiskLow},
	{"ad.ldap.search", "Run a scoped LDAP query with configured base DN and filter.", ADStageEnumerate, execution.RiskLow},
	{"ad.users.enum", "Enumerate domain user accounts and attributes.", ADStageEnumerate, execution.RiskLow},
	{"ad.groups.enum", "Enumerate domain groups and memberships.", ADStageEnumerate, execution.RiskLow},
	{"ad.computers.enum", "Enumerate domain-joined computers.", ADStageEnumerate, execution.RiskLow},
	{"ad.gpos.enum", "Enumerate Group Policy Objects and links.", ADStageEnumerate, execution.RiskLow},
	{"ad.ous.enum", "Enumerate organizational units.", ADStageEnumerate, execution.RiskLow},
	{"ad.trusts.enum", "Enumerate forest and domain trusts.", ADStageEnumerate, execution.RiskLow},
	{"ad.password_policy", "Query domain password and lockout policy.", ADStageEnumerate, execution.RiskLow},
	{"ad.delegation.enum", "Enumerate constrained and unconstrained delegation.", ADStageEnumerate, execution.RiskMedium},
	{"ad.acl.enum", "Enumerate ACLs on selected AD objects.", ADStageEnumerate, execution.RiskMedium},
	{"ad.admincount", "Enumerate privileged adminCount accounts.", ADStageEnumerate, execution.RiskLow},
	{"ad.session.enum", "Enumerate active user sessions on selected hosts.", ADStageEnumerate, execution.RiskMedium},
	{"ad.bloodhound", "Collect AD relationship data for graph analysis.", ADStageEnumerate, execution.RiskMedium},
	{"ad.kerberoast", "Request service tickets for configured SPNs for offline review.", ADStageAccess, execution.RiskHigh},
	{"ad.asrep_roast", "Attempt AS-REP roast on configured accounts.", ADStageAccess, execution.RiskHigh},
	{"ad.password_spray", "Run bounded credential spraying against selected accounts.", ADStageAccess, execution.RiskHigh},
	{"ad.dcsync", "Request directory replication rights for a scoped account.", ADStageAccess, execution.RiskHigh},
	{"ad.secretsdump", "Extract configured credential material from a target host.", ADStageAccess, execution.RiskHigh},
	{"ad.responder", "Run LLMNR/NBT-NS/MDNS poisoning in an isolated lab segment.", ADStageAccess, execution.RiskHigh},
	{"ad.ntlmrelayx", "Relay captured NTLM authentication to a configured target.", ADStageAccess, execution.RiskHigh},
	{"ad.petitpotam", "Test EFSRPC coercion in an isolated lab target.", ADStageAccess, execution.RiskHigh},
	{"ad.printerbug", "Test printer spooler coercion in an isolated lab target.", ADStageAccess, execution.RiskHigh},
	{"ad.zerologon", "Test Zerologon vulnerability state on a configured DC.", ADStageAccess, execution.RiskHigh},
	{"ad.nopac", "Exercise a Kerberos-constrained delegation NoPac path.", ADStageAccess, execution.RiskHigh},
	{"ad.shadow_credentials", "Configure a test shadow credential in the lab domain.", ADStageAccess, execution.RiskHigh},
	{"ad.laps", "Read LAPS-managed password through the configured identity.", ADStageAccess, execution.RiskHigh},
	{"ad.gmsa", "Enumerate and test gMSA permissions.", ADStageAccess, execution.RiskHigh},
	{"ad.ntlm", "Perform NTLM authentication with shared credentials.", ADStageAccess, execution.RiskMedium},
	{"ad.kerberos", "Request a Kerberos service ticket with shared credentials.", ADStageAccess, execution.RiskMedium},
	{"ad.pass_the_hash", "Authenticate with an NTLM hash from shared session state.", ADStageLateral, execution.RiskHigh},
	{"ad.pass_the_ticket", "Use a Kerberos ticket from shared session state.", ADStageLateral, execution.RiskHigh},
	{"ad.overpass_the_hash", "Request a TGT with an RC4 hash from shared session state.", ADStageLateral, execution.RiskHigh},
	{"ad.golden_ticket", "Forge a scoped golden ticket for lab validation.", ADStagePersist, execution.RiskHigh},
	{"ad.silver_ticket", "Forge a scoped service ticket for lab validation.", ADStagePersist, execution.RiskHigh},
	{"ad.skeleton_key", "Test a skeleton key persistence path in an isolated lab.", ADStagePersist, execution.RiskHigh},
	{"ad.diamond_ticket", "Forge a diamond ticket for lab validation.", ADStagePersist, execution.RiskHigh},
	{"ad.forged_ticket", "Use a preconfigured forged ticket from session state.", ADStageLateral, execution.RiskHigh},
	{"ad.psexec", "Execute a task on a host through PsExec semantics.", ADStageLateral, execution.RiskHigh},
	{"ad.smbexec", "Execute a task on a host through SMB exec semantics.", ADStageLateral, execution.RiskHigh},
	{"ad.wmiexec", "Execute a task on a host through WMI semantics.", ADStageLateral, execution.RiskHigh},
	{"ad.atexec", "Execute a task through the Windows Task Scheduler.", ADStageLateral, execution.RiskHigh},
	{"ad.dcom", "Execute a task through DCOM.", ADStageLateral, execution.RiskHigh},
	{"ad.winrm", "Run a task over WinRM.", ADStageLateral, execution.RiskHigh},
	{"ad.ssh", "Run a task over SSH with shared session state.", ADStageLateral, execution.RiskHigh},
	{"ad.rdp", "Interact with a host over RDP.", ADStageLateral, execution.RiskHigh},
	{"ad.vnc", "Interact with a host over VNC.", ADStageLateral, execution.RiskHigh},
	{"ad.add_computer", "Add a computer object to the lab domain.", ADStagePersist, execution.RiskHigh},
	{"ad.add_user", "Add a user object in the lab domain.", ADStagePersist, execution.RiskHigh},
	{"ad.add_group_member", "Add a member to a lab security group.", ADStagePersist, execution.RiskHigh},
	{"ad.set_dcsync", "Grant DCSync rights in the lab domain (admin approval).", ADStagePersist, execution.RiskHigh},
	{"ad.persistence.registry", "Install a registry-based persistence test fixture.", ADStagePersist, execution.RiskHigh},
	{"ad.report.sessions", "Summarize shared session state, evidence and credentials (redacted).", ADStageReport, execution.RiskLow},
}

// ADToolNames returns the 53 stable MCP tool names in manifest order.
func ADToolNames() []string {
	out := make([]string, 0, len(ADTools))
	for _, tool := range ADTools {
		out = append(out, tool.Name)
	}
	return out
}

// ADToolConfig converts the AD manifest into schema-described MCP tools. The
// executable is an operator-supplied adapter (for example qisha-ad) that speaks
// the documented --tool/--target/--options contract; Qisha never hardcodes an
// executable path, credential, listener or domain.
func ADToolConfig(adapter string) mcpbridge.Config {
	adapter = strings.TrimSpace(adapter)
	if adapter == "" {
		adapter = strings.TrimSpace(os.Getenv("QISHA_AD_ADAPTER"))
	}
	if adapter == "" {
		adapter = "qisha-ad"
	}
	tools := make([]mcpbridge.Tool, 0, len(ADTools))
	for _, ad := range ADTools {
		name := strings.TrimPrefix(ad.Name, "ad.")
		description := fmt.Sprintf("[%s] %s", ad.Stage, ad.Description)
		tools = append(tools, mcpbridge.Tool{
			Name:        ad.Name,
			Description: description,
			Category:    "ad",
			Risk:        ad.Risk,
			TargetParam: "target",
			Command: mcpbridge.CommandTemplate{
				Executable:     adapter,
				Args:           []string{"--tool", name, "--target", "{{target}}", "--options", "{{options}}"},
				TimeoutSeconds: 600,
			},
			InputSchema: mcpbridge.Schema{
				Type: "object",
				Properties: map[string]mcpbridge.Property{
					"target":  {Type: "string", Description: "Target domain controller, host or object identifier."},
					"options": {Type: "array", Description: "Tool-specific adapter arguments; never a shell string.", Items: &mcpbridge.Property{Type: "string"}},
				},
				Required: []string{"target"},
			},
		})
	}
	return mcpbridge.Config{ServerName: "qisha-ad-tools", Tools: tools}
}

// RegisterADTools adds all 53 AD tools to an existing MCP registry. It fails
// atomically if a name conflicts; callers can therefore detect configuration
// collisions at startup.
func RegisterADTools(reg *mcpbridge.Registry, adapter string) error {
	if reg == nil {
		return fmt.Errorf("ad tools: registry is required")
	}
	cfg := ADToolConfig(adapter)
	// Preflight duplicate names before mutating the live registry.
	for _, tool := range cfg.Tools {
		if _, exists := reg.Get(tool.Name); exists {
			return fmt.Errorf("ad tools: tool %q already registered", tool.Name)
		}
	}
	for _, tool := range cfg.Tools {
		if err := reg.Register(tool); err != nil {
			return fmt.Errorf("ad tools: register %s: %w", tool.Name, err)
		}
	}
	return nil
}
