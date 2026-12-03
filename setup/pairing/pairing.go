// Package pairing builds Controller Pairing secrets, payloads, and terminal QR codes.
package pairing

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

type controllerPairingPayload struct {
	URL  string `json:"url"`
	Code string `json:"code"`
}

// NewSecret creates a random one-time Controller Pairing secret and its SHA-256 hex hash.
func NewSecret() (secret string, hashHex string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("generate pairing secret: %w", err)
	}
	secret = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(secret))
	return secret, hex.EncodeToString(sum[:]), nil
}

// FormatPayload encodes the Controller Pairing JSON payload expected by the Lifecycle App.
func FormatPayload(controllerURL, secret string) (string, error) {
	trimmedURL := strings.TrimRight(strings.TrimSpace(controllerURL), "/")
	parsed, err := url.Parse(trimmedURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("valid http or https controller URL is required")
	}
	code := strings.TrimSpace(secret)
	if code == "" {
		return "", errors.New("pairing code is required")
	}

	raw, err := json.Marshal(controllerPairingPayload{
		URL:  trimmedURL,
		Code: code,
	})
	if err != nil {
		return "", fmt.Errorf("encode pairing payload: %w", err)
	}
	return string(raw), nil
}

// RenderTerminalQR renders payload as a compact terminal QR code.
func RenderTerminalQR(payload string) (string, error) {
	if strings.TrimSpace(payload) == "" {
		return "", errors.New("QR payload is required")
	}
	qr, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return "", fmt.Errorf("encode QR code: %w", err)
	}
	return qr.ToSmallString(false), nil
}
