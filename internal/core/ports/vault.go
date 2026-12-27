package ports

// Vault encrypts what has to be stored and read back, such as a mail server's password.
// The context names what the value is for; a value opens only with the one it was sealed with.
type Vault interface {
	Seal(plaintext, context string) (string, error)
	Open(sealed, context string) (string, error)
}
