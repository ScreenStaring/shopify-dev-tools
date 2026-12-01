package app

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jws"
	"github.com/lestrrat-go/jwx/v2/jwt"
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
		{name: "uppercase", input: "SHOP", want: "shop"},
		{name: "padded", input: " shop ", want: "shop"},
		{name: "myshopify domain", input: "shop.myshopify.com", wantErr: true},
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

func TestShopName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "subdomain", input: "my-shop", want: "my-shop"},
		{name: "myshopify domain", input: "my-shop.myshopify.com", want: "my-shop"},
		{name: "uppercase", input: "MY-SHOP.MYSHOPIFY.COM", want: "my-shop"},
		{name: "padded", input: " my-shop.myshopify.com ", want: "my-shop"},
		{name: "empty", input: "", wantErr: true},
		{name: "leading dot", input: ".myshopify.com", wantErr: true},
		{name: "underscore", input: "my_shop.myshopify.com", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := shopName(tt.input)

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

func TestPrivateKeyPath(t *testing.T) {
	tests := []struct {
		name     string
		shop     string
		override string
		want     string
	}{
		{name: "default", shop: "my-shop", want: "my-shop-private.pem"},
		{name: "override", shop: "my-shop", override: "keys/app.pem", want: "keys/app.pem"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := privateKeyPath(tt.shop, tt.override); got != tt.want {
				t.Fatalf("want %q, got %q", tt.want, got)
			}
		})
	}
}

func TestDecodeThumbprint(t *testing.T) {
	digest := make([]byte, 32)
	for i := range digest {
		digest[i] = byte(i)
	}

	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "hex", input: hex.EncodeToString(digest)},
		{name: "base64 URL", input: base64.RawURLEncoding.EncodeToString(digest)},
		{name: "base64 standard", input: base64.StdEncoding.EncodeToString(digest)},
		{name: "padded", input: " " + hex.EncodeToString(digest) + " "},
		{name: "wrong length", input: hex.EncodeToString(digest[:16]), wantErr: true},
		{name: "invalid", input: "not a thumbprint", wantErr: true},
		{name: "empty", input: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeThumbprint(tt.input)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("want error, got %x", got)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if !bytes.Equal(got, digest) {
				t.Fatalf("want %x, got %x", digest, got)
			}
		})
	}
}

func TestVerifyKey(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		key  crypto.Signer
	}{
		{name: "RSA", key: rsaKey},
		{name: "EC", key: ecKey},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publicDER, err := x509.MarshalPKIXPublicKey(tt.key.Public())
			if err != nil {
				t.Fatal(err)
			}
			privateDER, err := x509.MarshalPKCS8PrivateKey(tt.key)
			if err != nil {
				t.Fatal(err)
			}

			reference, err := jwk.FromRaw(tt.key.Public())
			if err != nil {
				t.Fatal(err)
			}
			thumbprint, err := reference.Thumbprint(crypto.SHA256)
			if err != nil {
				t.Fatal(err)
			}

			publicFile := writePEMKey(t, "PUBLIC KEY", publicDER)
			privateFile := writePEMKey(t, "PRIVATE KEY", privateDER)

			if err := verifyKey(thumbprint, publicFile); err != nil {
				t.Errorf("want public key to match: %s", err)
			}
			if err := verifyKey(thumbprint, privateFile); err != nil {
				t.Errorf("want private key to match: %s", err)
			}

			wrong := append([]byte(nil), thumbprint...)
			wrong[0] ^= 0xff
			if err := verifyKey(wrong, publicFile); err == nil {
				t.Error("want error for a mismatched thumbprint")
			}
		})
	}
}

func TestAssertionAlgorithm(t *testing.T) {
	tests := []struct {
		name    string
		key     func(t *testing.T) crypto.PrivateKey
		want    jwa.SignatureAlgorithm
		wantErr bool
	}{
		{
			name: "RSA",
			key: func(t *testing.T) crypto.PrivateKey {
				key, err := rsa.GenerateKey(rand.Reader, 2048)
				if err != nil {
					t.Fatal(err)
				}
				return key
			},
			want: jwa.RS256,
		},
		{
			name: "P-256 EC",
			key: func(t *testing.T) crypto.PrivateKey {
				key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				return key
			},
			want: jwa.ES256,
		},
		{
			name: "P-384 EC",
			key: func(t *testing.T) crypto.PrivateKey {
				key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				return key
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := assertionAlgorithm(tt.key(t))

			if tt.wantErr {
				if err == nil {
					t.Fatalf("want error, got %v", got)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if got != tt.want {
				t.Fatalf("want %v, got %v", tt.want, got)
			}
		})
	}
}

func writePEMKey(t *testing.T, blockType string, der []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "key.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestLoadPrivateKey(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	pkcs8RSA, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8EC, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}
	sec1EC, err := x509.MarshalECPrivateKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		blockType string
		der       []byte
	}{
		{name: "PKCS 8 RSA", blockType: "PRIVATE KEY", der: pkcs8RSA},
		{name: "PKCS 8 EC", blockType: "PRIVATE KEY", der: pkcs8EC},
		{name: "PKCS 1 RSA", blockType: "RSA PRIVATE KEY", der: x509.MarshalPKCS1PrivateKey(rsaKey)},
		{name: "SEC 1 EC", blockType: "EC PRIVATE KEY", der: sec1EC},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, err := loadPrivateKey(writePEMKey(t, tt.blockType, tt.der))
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if key == nil {
				t.Fatal("want a private key")
			}
		})
	}
}

func TestClientAssertion(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		key       crypto.PrivateKey
		publicKey crypto.PublicKey
		algorithm jwa.SignatureAlgorithm
	}{
		{name: "RSA", key: rsaKey, publicKey: &rsaKey.PublicKey, algorithm: jwa.RS256},
		{name: "EC", key: ecKey, publicKey: &ecKey.PublicKey, algorithm: jwa.ES256},
	}

	now := time.Unix(1792531200, 0)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signed, err := clientAssertion(tt.key, "my-kid", "client-123", "my-shop", now)
			if err != nil {
				t.Fatal(err)
			}

			if _, err := jws.Verify(signed, jws.WithKey(tt.algorithm, tt.publicKey)); err != nil {
				t.Fatalf("want a valid signature: %s", err)
			}

			message, err := jws.Parse(signed)
			if err != nil {
				t.Fatal(err)
			}
			if got := message.Signatures()[0].ProtectedHeaders().KeyID(); got != "my-kid" {
				t.Errorf("want kid %q, got %q", "my-kid", got)
			}
			if got := message.Signatures()[0].ProtectedHeaders().Algorithm(); got != tt.algorithm {
				t.Errorf("want alg %v, got %v", tt.algorithm, got)
			}

			token, err := jwt.Parse(signed, jwt.WithKey(tt.algorithm, tt.publicKey), jwt.WithValidate(false))
			if err != nil {
				t.Fatal(err)
			}

			if got := token.Issuer(); got != "client-123" {
				t.Errorf("want iss %q, got %q", "client-123", got)
			}
			if got := token.Subject(); got != "client-123" {
				t.Errorf("want sub %q, got %q", "client-123", got)
			}

			audience := token.Audience()
			if len(audience) != 1 || audience[0] != "https://my-shop.myshopify.com/admin/oauth/access_token" {
				t.Errorf("want aud %v, got %v", []string{"https://my-shop.myshopify.com/admin/oauth/access_token"}, audience)
			}

			// Shopify requires "aud" to be a JSON string, not an array.
			var claims map[string]interface{}
			if err := json.Unmarshal(message.Payload(), &claims); err != nil {
				t.Fatal(err)
			}
			if got, ok := claims["aud"].(string); !ok || got != "https://my-shop.myshopify.com/admin/oauth/access_token" {
				t.Errorf("want aud string %q, got %v", "https://my-shop.myshopify.com/admin/oauth/access_token", claims["aud"])
			}

			if got := token.IssuedAt(); !got.Equal(now) {
				t.Errorf("want iat %s, got %s", now, got)
			}
			if got := token.Expiration(); !got.Equal(now.Add(time.Minute)) {
				t.Errorf("want exp %s, got %s", now.Add(time.Minute), got)
			}
			if got := token.JwtID(); got == "" {
				t.Error("want a jti")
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
