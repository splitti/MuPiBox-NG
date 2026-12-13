package updater

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

const (
	publicReleaseHost = "releases.mupibox.de"
	// Raw Ed25519 public key. The matching private release key lives outside
	// the repository on the authorized publisher and is never shipped.
	trustedReleasePublicKeyBase64 = "bAIFmKxqb+7U550Im5XrDvz7gDobK3j0Q9ITJKHM/gA="
)

// ManifestSignatureRequired reports whether source is the official release
// source; manifests from every other source are used without a signature.
func ManifestSignatureRequired(source string) bool {
	return manifestSignatureRequired(source)
}

func manifestSignatureRequired(source string) bool {
	u, err := url.Parse(source)
	return err == nil && u.Scheme == "https" && u.Hostname() == publicReleaseHost
}

func trustedReleasePublicKey() (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(trustedReleasePublicKeyBase64)
	if err != nil {
		return nil, fmt.Errorf("decode embedded release public key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("embedded release public key has invalid length %d", len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

func verifyManifestSignature(data, signature []byte) error {
	pub, err := trustedReleasePublicKey()
	if err != nil {
		return err
	}
	return verifyEd25519(data, signature, pub)
}

// developerKeysPath lists additional Ed25519 public keys (base64, one per
// line, "#" comments) trusted for manifest sources other than the official
// one -- a developer's or a local mirror's signing key. Root-owned and
// only editable on the box itself (audit FINDING-012).
var developerKeysPath = "/etc/mupibox-ng/update-signing-keys"

func developerPublicKeys() []ed25519.PublicKey {
	file, err := os.Open(developerKeysPath)
	if err != nil {
		return nil
	}
	defer file.Close()
	var keys []ed25519.PublicKey
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if raw, err := base64.StdEncoding.DecodeString(line); err == nil && len(raw) == ed25519.PublicKeySize {
			keys = append(keys, ed25519.PublicKey(raw))
		}
	}
	return keys
}

// verifySourceSignature authenticates a manifest or release history
// downloaded from source. The official source must carry a valid signature
// of the embedded release key, as before. Any other source may stay
// unsigned (backward compatible; the server only allows such sources with an
// Admin password) -- but a signature it does publish must be valid for the
// release key or a developer key: a broken or foreign signature is never
// ignored (audit FINDING-012).
func verifySourceSignature(ctx context.Context, source string, data []byte) (signed bool, err error) {
	signature, fetchErr := fetchSignature(ctx, source)
	if manifestSignatureRequired(source) {
		if fetchErr != nil {
			return false, fmt.Errorf("fetch signature: %w", fetchErr)
		}
		if err := verifyManifestSignature(data, signature); err != nil {
			return false, fmt.Errorf("verify signature: %w", err)
		}
		return true, nil
	}
	if fetchErr != nil {
		return false, nil
	}
	if verifyManifestSignature(data, signature) == nil {
		return true, nil
	}
	for _, key := range developerPublicKeys() {
		if verifyEd25519(data, signature, key) == nil {
			return true, nil
		}
	}
	return false, errors.New("verify signature: the source publishes a signature that matches no trusted key")
}

func fetchSignature(ctx context.Context, source string) ([]byte, error) {
	tmp, err := os.CreateTemp("", "mupibox-signature-*.sig")
	if err != nil {
		return nil, err
	}
	path := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(path)
	if err := Download(ctx, source+".sig", path); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

func verifyEd25519(data, signature []byte, publicKey ed25519.PublicKey) error {
	if len(signature) != ed25519.SignatureSize {
		return fmt.Errorf("invalid Ed25519 signature length %d", len(signature))
	}
	if len(publicKey) != ed25519.PublicKeySize || !ed25519.Verify(publicKey, data, signature) {
		return fmt.Errorf("Ed25519 signature verification failed")
	}
	return nil
}
