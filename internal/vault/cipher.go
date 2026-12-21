package vault

// BlobCipher abstracts at-rest and sync storage encryption. Phase 1 ships only
// the plaintext NoopCipher; future E2EE can supply a real implementation without
// changing sync or storage call sites.
type BlobCipher interface {
	Encrypt(plaintext []byte) ([]byte, error)
	Decrypt(ciphertext []byte) ([]byte, error)
}

// NoopCipher is the identity BlobCipher used in the MVP.
type NoopCipher struct{}

// NoopBlobCipher is an alias for NoopCipher for discoverability.
type NoopBlobCipher = NoopCipher

// Encrypt returns plaintext unchanged.
func (NoopCipher) Encrypt(plaintext []byte) ([]byte, error) { return plaintext, nil }

// Decrypt returns ciphertext unchanged.
func (NoopCipher) Decrypt(ciphertext []byte) ([]byte, error) { return ciphertext, nil }

// WithCipher injects a BlobCipher implementation (default NoopCipher).
func WithCipher(cipher BlobCipher) Option {
	return func(o *Options) {
		if cipher != nil {
			o.Cipher = cipher
		}
	}
}
