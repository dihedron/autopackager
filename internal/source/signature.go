package source

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/ProtonMail/go-crypto/openpgp"
)

var keyBlock = []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----")

// signature is a detached OpenPGP signature and the key file its signer must be in.
type signature struct{ url, dir, key string }

// check verifies that signature s, read from sig, covers signed.
func (s signature) check(signed io.Reader, sig []byte) error {
	ring, err := readKeys(s.dir, s.key)
	if err != nil {
		return err
	}
	verify := openpgp.CheckDetachedSignature
	if bytes.HasPrefix(bytes.TrimSpace(sig), []byte("-----BEGIN")) {
		verify = openpgp.CheckArmoredDetachedSignature
	}
	// expired and revoked keys are refused: the maintainer updates the key file
	if _, err := verify(ring, signed, bytes.NewReader(sig), nil); err != nil {
		return fmt.Errorf("signature %s, keys of %s: %w", s.url, s.key, err)
	}
	return nil
}

// readKeys reads the key file of the repository dir, never following links out of it.
func readKeys(dir, name string) (ring openpgp.EntityList, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", dir, err)
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	f, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("key file %s: %w", name, err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	b, err := io.ReadAll(io.LimitReader(f, maxDocument+1))
	if err != nil {
		return nil, fmt.Errorf("key file %s: %w", name, err)
	}
	if len(b) > maxDocument {
		return nil, fmt.Errorf("key file %s is larger than %d bytes", name, maxDocument)
	}
	ring, err = parseKeys(b)
	if err != nil {
		return nil, fmt.Errorf("key file %s: %w", name, err)
	}
	return ring, nil
}

// parseKeys reads a binary key ring, or every armored block of a text such as the
// KEYS files projects publish. Blocks holding only unsupported keys are skipped.
func parseKeys(b []byte) (openpgp.EntityList, error) {
	if !bytes.Contains(b, keyBlock) {
		ring, err := openpgp.ReadKeyRing(bytes.NewReader(b))
		if err == nil && len(ring) == 0 {
			err = errors.New("no public key")
		}
		return ring, err
	}
	var all openpgp.EntityList
	var failed error
	for i := bytes.Index(b, keyBlock); i >= 0; i = bytes.Index(b, keyBlock) {
		b = b[i:]
		end := len(b)
		if next := bytes.Index(b[len(keyBlock):], keyBlock); next >= 0 {
			end = next + len(keyBlock)
		}
		ring, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(b[:end]))
		all, failed = append(all, ring...), errors.Join(failed, err)
		b = b[end:]
	}
	if len(all) == 0 {
		return nil, errors.Join(errors.New("no usable public key"), failed)
	}
	return all, nil
}
