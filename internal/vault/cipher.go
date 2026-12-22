package vault

import "io"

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

// StreamingBlobCipher is the optional evolution seam for future chunked E2EE
// (Phase 2+). Phase 1 keeps BlobCipher/NoopCipher and streams NoopCipher asset
// files directly; a future implementation can implement this interface so
// WebDAV upload/download and asset storage avoid buffering whole blobs in memory.
type StreamingBlobCipher interface {
	BlobCipher
	// EncryptStream writes ciphertext for src to dst.
	EncryptStream(dst io.Writer, src io.Reader) error
	// DecryptStream writes plaintext for src to dst.
	DecryptStream(dst io.Writer, src io.Reader) error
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
