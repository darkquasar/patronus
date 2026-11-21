package diff

import "fmt"

// Install-model plan data (IM-11, IM-21, IM-24, IM-26). These describe package
// intent in a change set without importing the provisioning service; the
// planner fills them and the renderer, JSON output and state writer consume
// them. Explicit false values are encoded because they are recorded intent.

// Block reasons: why a plan item is blocked and nothing is fetched or written.
const (
	BlockNeed         = "need"         // a declared or implied host tool is absent
	BlockPlatform     = "platform"     // host outside the declared platforms
	BlockOrigin       = "origin"       // no usable origin, or an undeclared explicit origin
	BlockConsent      = "consent"      // delegated manager or origin switch without consent
	BlockOwnership    = "ownership"    // unknown or conflicting content at the destination
	BlockRoot         = "root"         // a dependent project root is missing, relocated or drifted
	BlockVerification = "verification" // pin, attestation or trust material cannot be established
)

var blockReasons = map[string]bool{
	BlockNeed: true, BlockPlatform: true, BlockOrigin: true, BlockConsent: true,
	BlockOwnership: true, BlockRoot: true, BlockVerification: true,
}

// Block names the reason an item is blocked, a human detail, and what was
// tried (tools, platforms or origins) so the message can be rendered without
// guessing.
type Block struct {
	Reason string   `json:"reason"`
	Detail string   `json:"detail"`
	Tried  []string `json:"tried,omitempty"`
}

// Validate rejects unknown reasons and empty details.
func (b Block) Validate() error {
	if !blockReasons[b.Reason] {
		return fmt.Errorf("unknown block reason %q", b.Reason)
	}
	if b.Detail == "" {
		return fmt.Errorf("block %s: missing detail", b.Reason)
	}
	return nil
}

// Advisory kinds: display-only text attached to a package item.
const (
	AdvisoryUsage          = "usage"
	AdvisoryExternalWiring = "external-wiring"
	AdvisoryUninstall      = "uninstall"
	AdvisoryCleanup        = "cleanup"
)

var advisoryKinds = map[string]bool{AdvisoryUsage: true, AdvisoryExternalWiring: true, AdvisoryUninstall: true, AdvisoryCleanup: true}

// Advisory is shown, never executed.
type Advisory struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Validate rejects unknown kinds and empty text.
func (a Advisory) Validate() error {
	if !advisoryKinds[a.Kind] {
		return fmt.Errorf("unknown advisory kind %q", a.Kind)
	}
	if a.Text == "" {
		return fmt.Errorf("advisory %s: empty text", a.Kind)
	}
	return nil
}

// TreeMember is one candidate inventory member of a tree placement with its
// executable intent.
type TreeMember struct {
	Path       string `json:"path"`
	SHA256     string `json:"sha256"`
	Executable bool   `json:"executable"`
}

// CommandMaterialization is a command-path reference as the plan renders it:
// symbolic while the package is pending, the recorded path once installation
// observations exist. No empty or unresolved placeholder is ever written.
type CommandMaterialization struct {
	Package string `json:"package"`
	Export  string `json:"export,omitempty"`
	Path    string `json:"path,omitempty"`
	Pending bool   `json:"pending"`
}

// String renders the symbolic reference while pending and the path afterwards.
func (c CommandMaterialization) String() string {
	if c.Pending || c.Path == "" {
		if c.Export == "" {
			return "{package:" + c.Package + ":command}"
		}
		return "{package:" + c.Package + ":command:" + c.Export + "}"
	}
	return c.Path
}

// PackageIntent is the plan's view of one package: the selected origin and
// reference, placement mode and host platform, whether tree classification is
// pending verified acquisition, any block, the candidate tree members, the
// command materializations and advisories to display.
type PackageIntent struct {
	Package    string                   `json:"package"`
	Origin     string                   `json:"origin"`
	Reference  string                   `json:"reference,omitempty"`
	Placement  string                   `json:"placement,omitempty"` // binary | tree | "" for delegated
	Platform   string                   `json:"platform,omitempty"`
	Pending    bool                     `json:"pending"` // content classification pending verified acquisition
	Blocked    *Block                   `json:"blocked,omitempty"`
	Members    []TreeMember             `json:"members,omitempty"`
	Commands   []CommandMaterialization `json:"commands,omitempty"`
	Advisories []Advisory               `json:"advisories,omitempty"`
}
