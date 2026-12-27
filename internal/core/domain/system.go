package domain

// SetupState is how far the first-run setup got.
type SetupState string

// The stages of the first-run setup.
const (
	SetupPending  SetupState = "pending"
	SetupComplete SetupState = "complete"
)

// Installation describes what is running. It stays the same while it runs.
type Installation struct {
	Name      string
	Version   string
	Commit    string
	BuildDate string
	PublicURL string
}

// SystemMeta describes the running installation and how far it is set up.
type SystemMeta struct {
	Installation

	Setup          SetupState
	MailConfigured bool
}
