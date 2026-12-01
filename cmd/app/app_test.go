package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestKeyAlgorithm(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr string
	}{
		{name: "empty defaults to EC", input: "", want: algorithmEC},
		{name: "EC", input: "EC", want: algorithmEC},
		{name: "lowercase ec", input: "ec", want: algorithmEC},
		{name: "padded ec", input: " EC ", want: algorithmEC},
		{name: "RSA", input: "RSA", want: algorithmRSA},
		{name: "lowercase rsa", input: "rsa", want: algorithmRSA},
		{name: "invalid", input: "ES256", wantErr: "Algorithm must be RSA or EC"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := keyAlgorithm(tt.input)

			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("want error %q, got %v", tt.wantErr, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if got != tt.want {
				t.Fatalf("want %q, got %q", tt.want, got)
			}
		})
	}
}

func TestKeyName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "name", input: "shop", want: "shop"},
		{name: "name with dashes", input: "my-shop-123", want: "my-shop-123"},
		{name: "full domain", input: "shop.myshopify.com", want: "shop"},
		{name: "uppercase", input: "SHOP.myshopify.com", want: "shop"},
		{name: "padded", input: " shop ", want: "shop"},
		{name: "padded full domain", input: " shop.myshopify.com ", want: "shop"},
		{name: "custom domain", input: "shop.example.com", wantErr: true},
		{name: "empty", input: "", wantErr: true},
		{name: "leading dash", input: "-shop", wantErr: true},
		{name: "underscore", input: "my_shop", wantErr: true},
		{name: "space", input: "my shop", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := keyName(tt.input)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("want error, got %q", got)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if got != tt.want {
				t.Fatalf("want %q, got %q", tt.want, got)
			}
		})
	}
}

func TestPublicJWKEC(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	data, err := publicJWK(&key.PublicKey, "my-kid", algorithmEC)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]interface{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}

	checks := map[string]string{
		"kty": "EC",
		"crv": "P-256",
		"kid": "my-kid",
		"alg": "ES256",
		"use": "sig",
	}
	for field, want := range checks {
		if got := doc[field]; got != want {
			t.Errorf("want %s %q, got %v", field, want, got)
		}
	}

	for _, field := range []string{"x", "y"} {
		if v, ok := doc[field].(string); !ok || v == "" {
			t.Errorf("want non-empty %s, got %v", field, doc[field])
		}
	}

	if _, ok := doc["d"]; ok {
		t.Error("JWK must not contain the private key")
	}
}

func TestPublicJWKRSA(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	data, err := publicJWK(&key.PublicKey, "rsa-kid", algorithmRSA)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]interface{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}

	checks := map[string]string{
		"kty": "RSA",
		"kid": "rsa-kid",
		"alg": "RS256",
		"use": "sig",
	}
	for field, want := range checks {
		if got := doc[field]; got != want {
			t.Errorf("want %s %q, got %v", field, want, got)
		}
	}

	for _, field := range []string{"n", "e"} {
		if v, ok := doc[field].(string); !ok || v == "" {
			t.Errorf("want non-empty %s, got %v", field, doc[field])
		}
	}
}

func TestEnsureKeyPairGeneratesMissing(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not available")
	}

	name := filepath.Join(t.TempDir(), "test")

	if err := ensureKeyPair(name, algorithmEC, false); err != nil {
		t.Fatal(err)
	}

	if !fileExists(privateKeyFile(name)) || !fileExists(publicKeyFile(name)) {
		t.Fatal("want both key files")
	}
}

func TestEnsureKeyPairRejectsExisting(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not available")
	}

	name := filepath.Join(t.TempDir(), "test")

	if err := ensureKeyPair(name, algorithmEC, false); err != nil {
		t.Fatal(err)
	}

	if err := ensureKeyPair(name, algorithmEC, false); err == nil {
		t.Fatal("want error when the key pair exists")
	}
}

func TestEnsureKeyPairForce(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not available")
	}

	name := filepath.Join(t.TempDir(), "test")

	if err := ensureKeyPair(name, algorithmEC, false); err != nil {
		t.Fatal(err)
	}

	original, err := os.ReadFile(privateKeyFile(name))
	if err != nil {
		t.Fatal(err)
	}

	if err := ensureKeyPair(name, algorithmRSA, true); err != nil {
		t.Fatal(err)
	}

	current, err := os.ReadFile(privateKeyFile(name))
	if err != nil {
		t.Fatal(err)
	}
	if string(current) == string(original) {
		t.Fatal("want a new key pair")
	}

	if _, ok := parsePrivateKey(t, privateKeyFile(name)).(*rsa.PrivateKey); !ok {
		t.Fatal("want an RSA private key")
	}
}

func TestEnsureKeyPairForceWithPartialPair(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not available")
	}

	name := filepath.Join(t.TempDir(), "test")

	if err := ensureKeyPair(name, algorithmEC, false); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(publicKeyFile(name)); err != nil {
		t.Fatal(err)
	}

	if err := ensureKeyPair(name, algorithmEC, false); err == nil {
		t.Fatal("want error when only the private key exists")
	}

	if err := ensureKeyPair(name, algorithmEC, true); err != nil {
		t.Fatalf("want --force to recreate the missing key: %s", err)
	}
	if !fileExists(privateKeyFile(name)) || !fileExists(publicKeyFile(name)) {
		t.Fatal("want both key files")
	}
}

func parsePrivateKey(t *testing.T, path string) interface{} {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	block, _ := pem.Decode(data)
	if block == nil {
		t.Fatal("no PEM block found")
	}

	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}

	return key
}

func TestGenerateKeyPairEC(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not available")
	}

	name := filepath.Join(t.TempDir(), "test")

	if err := generateKeyPair(name, algorithmEC); err != nil {
		t.Fatal(err)
	}

	if _, ok := parsePrivateKey(t, privateKeyFile(name)).(*ecdsa.PrivateKey); !ok {
		t.Fatal("want an EC private key")
	}

	publicKey, err := loadPublicKey(publicKeyFile(name))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := publicKey.(*ecdsa.PublicKey); !ok {
		t.Fatalf("unexpected public key type: %T", publicKey)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(privateKeyFile(name))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Errorf("want private key mode 0600, got %04o", perm)
		}
	}
}
