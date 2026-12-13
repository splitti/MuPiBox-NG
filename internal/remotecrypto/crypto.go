package remotecrypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/crypto/hkdf"
)

const (
	SecretBytes = 32
	NonceBytes  = 16
	Protocol    = "mupibox-remote-v2"
)

const (
	ProofApp   = "app-proof"
	ProofBox   = "box-proof"
	ProofReady = "ready-proof"
)

const (
	DirectionAppToBox uint32 = 0x41505031 // APP1
	DirectionBoxToApp uint32 = 0x424f5831 // BOX1
)

func RandomToken(bytes int) (string, error) {
	if bytes <= 0 {
		return "", errors.New("token size must be positive")
	}
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func DecodeSecret(encoded string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("decode remote secret: %w", err)
	}
	if len(raw) != SecretBytes {
		return nil, fmt.Errorf("remote secret must be %d bytes", SecretBytes)
	}
	return raw, nil
}

func DecodeNonce(encoded string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("decode session nonce: %w", err)
	}
	if len(raw) != NonceBytes {
		return nil, fmt.Errorf("session nonce must be %d bytes", NonceBytes)
	}
	return raw, nil
}

func GenerateEphemeral() (*ecdh.PrivateKey, string, error) {
	privateKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	return privateKey, base64.RawURLEncoding.EncodeToString(privateKey.PublicKey().Bytes()), nil
}

func decodePublicKey(encoded string) (*ecdh.PublicKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("decode ephemeral public key: %w", err)
	}
	if len(raw) != 65 {
		return nil, errors.New("invalid P-256 public key length")
	}
	publicKey, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, fmt.Errorf("parse ephemeral public key: %w", err)
	}
	return publicKey, nil
}

func Transcript(channel, appNonce, boxNonce, appPublic, boxPublic string) ([]byte, error) {
	if strings.TrimSpace(channel) == "" {
		return nil, errors.New("channel is required")
	}
	if _, err := DecodeNonce(appNonce); err != nil {
		return nil, err
	}
	if _, err := DecodeNonce(boxNonce); err != nil {
		return nil, err
	}
	if _, err := decodePublicKey(appPublic); err != nil {
		return nil, err
	}
	if _, err := decodePublicKey(boxPublic); err != nil {
		return nil, err
	}
	return []byte(strings.Join([]string{Protocol, channel, appNonce, boxNonce, appPublic, boxPublic}, "\x00")), nil
}

func proofBytes(master, transcript []byte, label string) ([]byte, error) {
	if len(master) != SecretBytes {
		return nil, fmt.Errorf("master secret must be %d bytes", SecretBytes)
	}
	if len(transcript) == 0 {
		return nil, errors.New("handshake transcript is required")
	}
	mac := hmac.New(sha256.New, master)
	_, _ = mac.Write(transcript)
	_, _ = mac.Write([]byte("\x00" + label))
	return mac.Sum(nil), nil
}

func Proof(master, transcript []byte, label string) (string, error) {
	sum, err := proofBytes(master, transcript, label)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sum), nil
}

func VerifyProof(master, transcript []byte, label, encoded string) bool {
	actual, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(actual) != sha256.Size {
		return false
	}
	expected, err := proofBytes(master, transcript, label)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func deriveForwardSecure(ikm, transcript []byte, label string) ([]byte, error) {
	salt := sha256.Sum256(transcript)
	reader := hkdf.New(sha256.New, ikm, salt[:], []byte(Protocol+"\x00"+label))
	key := make([]byte, 32)
	if _, err := io.ReadFull(reader, key); err != nil {
		return nil, err
	}
	return key, nil
}

// DeriveForwardSecureSession combines a fresh ephemeral P-256 ECDH secret with
// a PSK-derived transcript binder. Recording a session and later learning the
// long-term pairing key is therefore insufficient to reconstruct old traffic.
func DeriveForwardSecureSession(master []byte, privateKey *ecdh.PrivateKey, peerPublicEncoded string, transcript []byte) (appToBox, boxToApp []byte, err error) {
	if len(master) != SecretBytes {
		return nil, nil, fmt.Errorf("master secret must be %d bytes", SecretBytes)
	}
	if privateKey == nil {
		return nil, nil, errors.New("ephemeral private key is required")
	}
	peerPublic, err := decodePublicKey(peerPublicEncoded)
	if err != nil {
		return nil, nil, err
	}
	shared, err := privateKey.ECDH(peerPublic)
	if err != nil {
		return nil, nil, fmt.Errorf("derive ECDH secret: %w", err)
	}
	binder, err := proofBytes(master, transcript, "session")
	if err != nil {
		return nil, nil, err
	}
	ikm := make([]byte, 0, len(shared)+len(binder))
	ikm = append(ikm, shared...)
	ikm = append(ikm, binder...)
	appToBox, err = deriveForwardSecure(ikm, transcript, "app-to-box")
	if err != nil {
		return nil, nil, err
	}
	boxToApp, err = deriveForwardSecure(ikm, transcript, "box-to-app")
	if err != nil {
		return nil, nil, err
	}
	return appToBox, boxToApp, nil
}

func aead(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("session key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func directionLabel(direction uint32) string {
	if direction == DirectionAppToBox {
		return "app-to-box"
	}
	if direction == DirectionBoxToApp {
		return "box-to-app"
	}
	return "unknown"
}

func messageNonce(direction uint32, seq uint64) []byte {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint32(nonce[:4], direction)
	binary.BigEndian.PutUint64(nonce[4:], seq)
	return nonce
}

func aad(channel string, direction uint32, seq uint64) []byte {
	return []byte(Protocol + "|" + channel + "|" + directionLabel(direction) + "|" + strconv.FormatUint(seq, 10))
}

func Seal(key []byte, channel string, direction uint32, seq uint64, plaintext []byte) (string, error) {
	if seq == 0 {
		return "", errors.New("sequence must start at 1")
	}
	gcm, err := aead(key)
	if err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nil, messageNonce(direction, seq), plaintext, aad(channel, direction, seq))
	return base64.RawURLEncoding.EncodeToString(ciphertext), nil
}

func Open(key []byte, channel string, direction uint32, seq uint64, encoded string) ([]byte, error) {
	if seq == 0 {
		return nil, errors.New("sequence must start at 1")
	}
	ciphertext, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode ciphertext: %w", err)
	}
	gcm, err := aead(key)
	if err != nil {
		return nil, err
	}
	plaintext, err := gcm.Open(nil, messageNonce(direction, seq), ciphertext, aad(channel, direction, seq))
	if err != nil {
		return nil, errors.New("remote message authentication failed")
	}
	return plaintext, nil
}
