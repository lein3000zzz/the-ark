package domain

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// PluginBundleFile is what says what a plugin is, before it runs for the first time.
const PluginBundleFile = "ark-plugin.json"

const (
	maxBundlePath      = 200
	maxBundleSignature = 4000
)

// digest is a SHA-256 as hex digits.
var digest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// PluginPermission is something that an external plugin may do only if an admin has said so.
type PluginPermission string

// What can be allowed.
const (
	PermissionNetworkOutbound PluginPermission = "network:outbound"
	PermissionNetworkPrivate  PluginPermission = "network:private"
	PermissionSecretsRead     PluginPermission = "secrets:read"
	PermissionActionsExecute  PluginPermission = "actions:execute"
	PermissionEmbedsPublic    PluginPermission = "embeds:public"
)

// PluginPermissions lists them.
func PluginPermissions() []PluginPermission {
	return []PluginPermission{
		PermissionNetworkOutbound, PermissionNetworkPrivate, PermissionSecretsRead, PermissionActionsExecute, PermissionEmbedsPublic,
	}
}

// NormalizePermissions returns each permission once and in the usual order, or says which is unknown.
func NormalizePermissions(given []PluginPermission) ([]PluginPermission, error) {
	for _, permission := range given {
		if !slices.Contains(PluginPermissions(), permission) {
			return nil, Invalid("this version does not know the permission %q", CleanReason(string(permission)))
		}
	}

	return slices.DeleteFunc(PluginPermissions(), func(known PluginPermission) bool { return !slices.Contains(given, known) }), nil
}

// ExternalStatus is how an external plugin is doing.
type ExternalStatus string

// How it can be doing.
const (
	// ExternalPending waits for an admin to look at its permissions.
	ExternalPending ExternalStatus = "pending_approval"
	ExternalStopped ExternalStatus = "stopped"
	ExternalRunning ExternalStatus = "running"
	// ExternalCrashed ended by itself, or did not start.
	ExternalCrashed ExternalStatus = "crashed"
	// ExternalChecksum has a program that is not the one that was installed.
	ExternalChecksum ExternalStatus = "checksum_mismatch"
	// ExternalSignature has a program that nobody who is trusted has signed.
	ExternalSignature ExternalStatus = "signature_invalid"
)

// PluginBundle is what an ark-plugin.json says.
type PluginBundle struct {
	ID          string
	Name        string
	Version     string
	Description string
	Category    PluginCategory
	// Binary is the path of the program below the directory of the plugin.
	Binary string
	// SHA256 is the digest that the program has to have.
	SHA256      string
	Permissions []PluginPermission
	// MinArkVersion is the oldest version that it works with, or empty.
	MinArkVersion string
	// Signature is the text of a minisign signature of the program, or empty.
	Signature string
	// Raw is all of it as an object.
	Raw json.RawMessage
}

// ParsePluginBundle reads an ark-plugin.json, which comes from somebody else. Fields that it does not know
// are left alone, as a newer version may have them.
func ParsePluginBundle(raw []byte) (PluginBundle, error) {
	var file struct {
		ID            string             `json:"id"`
		Name          string             `json:"name"`
		Version       string             `json:"version"`
		Description   string             `json:"description"`
		Category      PluginCategory     `json:"category"`
		Binary        string             `json:"binary"`
		SHA256        string             `json:"sha256"`
		Permissions   []PluginPermission `json:"permissions"`
		MinArkVersion string             `json:"min_ark_version"`
		Signature     string             `json:"signature"`
	}

	object, err := CleanObject(raw)
	if err == nil {
		err = json.Unmarshal(object, &file)
	}

	if err != nil {
		return PluginBundle{}, Invalid("its %s cannot be read", PluginBundleFile)
	}

	// The same rules as for what the plugin says itself once it runs.
	manifest, err := PluginManifest{
		ID: file.ID, Name: file.Name, Version: file.Version, Description: file.Description, Category: file.Category, Source: PluginExternal,
	}.Normalize()
	if err != nil {
		return PluginBundle{}, err
	}

	bundle := PluginBundle{
		ID: manifest.ID, Name: manifest.Name, Version: manifest.Version, Description: manifest.Description, Category: manifest.Category,
		Binary: file.Binary, SHA256: strings.ToLower(strings.TrimSpace(file.SHA256)),
		MinArkVersion: strings.TrimSpace(file.MinArkVersion), Signature: strings.TrimSpace(file.Signature), Raw: object,
	}

	if bundle.Version == "" {
		return PluginBundle{}, Invalid("it needs a version")
	}

	// Also without a backslash, which leads elsewhere on some systems.
	if !fs.ValidPath(bundle.Binary) || bundle.Binary == "." || bundle.Binary == PluginBundleFile || len(bundle.Binary) > maxBundlePath ||
		!cleanLine(bundle.Binary) || strings.ContainsAny(bundle.Binary, `\:`) {
		return PluginBundle{}, Invalid("its binary must be the path of a file within the bundle")
	}

	if !digest.MatchString(bundle.SHA256) {
		return PluginBundle{}, Invalid("its sha256 must be the 64 hex digits of the program's digest")
	}

	if !ValidSignatureText(bundle.Signature) {
		return PluginBundle{}, Invalid("its signature must be the text of a minisign signature")
	}

	if bundle.Permissions, err = NormalizePermissions(file.Permissions); err != nil {
		return PluginBundle{}, err
	}

	return bundle, nil
}

// ValidSignatureText says whether something can be the text of a signature at all.
func ValidSignatureText(text string) bool {
	return len(text) <= maxBundleSignature && utf8.ValidString(text) &&
		!strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' })
}

// InstalledPlugin is a plugin that did not come with The Ark. It is a program of its own, which runs only
// while it is the one that was installed, and may do all that it asks for.
type InstalledPlugin struct {
	ID          string
	Name        string
	Version     string
	Description string
	Category    PluginCategory
	// BinaryPath is that of the program below the directory for plugins.
	BinaryPath string
	// SHA256 is looked at before every start.
	SHA256    string
	Signature string
	// Manifest is the ark-plugin.json that it was installed with.
	Manifest json.RawMessage

	Requested []PluginPermission
	Approved  []PluginPermission
	// Enabled says that it is to run, also after a restart.
	Enabled bool
	// AllowUnsandboxed says that it may run where the system cannot lock it in.
	AllowUnsandboxed bool

	Status        ExternalStatus
	LastError     string
	LastStartedAt *time.Time
	InstalledAt   time.Time
	UpdatedAt     time.Time
}

// Missing lists the permissions that it asks for and does not have.
func (p InstalledPlugin) Missing() []PluginPermission {
	missing := []PluginPermission{}

	for _, permission := range p.Requested {
		if !slices.Contains(p.Approved, permission) {
			missing = append(missing, permission)
		}
	}

	return missing
}

// May says whether it was allowed to do something.
func (p InstalledPlugin) May(permission PluginPermission) bool {
	return slices.Contains(p.Requested, permission) && slices.Contains(p.Approved, permission)
}

// Upgrade returns the plugin as another bundle has it. What was allowed stays allowed, but one that asks
// for more is off until someone has looked at that. A new one is off as well.
func (p InstalledPlugin) Upgrade(bundle PluginBundle, at time.Time) (next InstalledPlugin, changed bool) {
	next = p
	next.ID, next.Name, next.Version, next.Description, next.Category = bundle.ID, bundle.Name, bundle.Version, bundle.Description, bundle.Category
	next.BinaryPath, next.SHA256, next.Signature, next.Manifest = bundle.ID+"/"+bundle.Binary, bundle.SHA256, bundle.Signature, bundle.Raw
	next.Requested = append([]PluginPermission{}, bundle.Permissions...)
	next.Approved = append([]PluginPermission{}, slices.DeleteFunc(slices.Clone(p.Approved), func(permission PluginPermission) bool {
		return !slices.Contains(bundle.Permissions, permission)
	})...)

	fresh := p.InstalledAt.IsZero()

	changed = fresh || next.Name != p.Name || next.Version != p.Version || next.Description != p.Description || next.Category != p.Category ||
		next.BinaryPath != p.BinaryPath || next.SHA256 != p.SHA256 || next.Signature != p.Signature || !slices.Equal(next.Requested, p.Requested)
	if !changed {
		return p, false
	}

	if next.UpdatedAt = at; fresh {
		next.InstalledAt = at
	}

	if fresh || len(next.Missing()) > 0 {
		next.Enabled, next.AllowUnsandboxed = false, false
		next.Status, next.LastError = ExternalPending, ""
	} else if next.LastError = ""; next.Status != ExternalPending {
		// What was wrong was wrong with the other one.
		next.Status = ExternalStopped
	}

	return next, true
}

// PluginHostInfo is what the part that runs external plugins can do here.
type PluginHostInfo struct {
	// Configured says whether there is a directory for them. Without one, there are none.
	Configured bool
	// Sandbox says whether the system can lock a program in.
	Sandbox bool
	// SignatureRequired says that only those run that somebody who is trusted has signed.
	SignatureRequired bool
	// MaxBundleSize is how many bytes an archive can have.
	MaxBundleSize int64
}

// PluginProblem is why something in the directory for plugins is not one.
type PluginProblem struct {
	// ID is the name of its directory.
	ID     string
	Status ExternalStatus
	Reason string
}

// PluginStartError is why a plugin does not run.
type PluginStartError struct {
	// Status is what that makes of the plugin.
	Status ExternalStatus
	Reason string
}

func (e *PluginStartError) Error() string { return e.Reason }
