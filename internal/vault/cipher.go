package vault

// BlobCipher abstracts at-rest and sync storage encryption. Phase 1 ships only
// the plaintext NoopCipher; future E2EE can supply a real implementation via
// WithCipher without changing sync or storage call sites.
//
// The default sync path (websync.NewEngine with Options.Cipher omitted) reads
// the configured cipher from Vault.Cipher, so node/asset/conflict/vault.json
// storage and WebDAV transfer all pass through this seam. E2EE key derivation,
// key management UI and ciphertext formats remain required future extensions.
type BlobCipher interface {
	Encrypt(plaintext []byte) ([]byte, error)
	Decrypt(ciphertext []byte) ([]byte, error)
}

// NoopCipher is the identity BlobCipher used in the MVP.
type NoopCipher struct{}

// Encrypt returns plaintext unchanged.
func (NoopCipher) Encrypt(plaintext []byte) ([]byte, error) { return plaintext, nil }

// Decrypt returns ciphertext unchanged.
func (NoopCipher) Decrypt(ciphertext []byte) ([]byte, error) { return ciphertext, nil }

// WithCipher injects the BlobCipher used by a Vault (default NoopCipher). The
// configured cipher is honored by the vault storage layer and by the default
// sync engine created from that vault.
func WithCipher(cipher BlobCipher) Option {
	return func(o *Options) {
		if cipher != nil {
			o.Cipher = cipher
		}
	}
}
