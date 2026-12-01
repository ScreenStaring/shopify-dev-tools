package app

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/cheynewallace/tabby"
	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/urfave/cli/v2"
)

const (
	algorithmEC  = "EC"
	algorithmRSA = "RSA"

	signingAlgorithmEC  = "ES256"
	signingAlgorithmRSA = "RS256"

	rsaKeyBits = 3072
	ecCurve    = "P-256"

	tokenEndpoint       = "https://%s.myshopify.com/admin/oauth/access_token"
	clientAssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

	assertionLifetime = 60 * time.Second
)

var keyNamePattern = regexp.MustCompile(`\A[a-z0-9][a-z0-9-]*\z`)

var Cmd cli.Command

// keyAlgorithm normalizes and validates the --algorithm value.
func keyAlgorithm(raw string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "", algorithmEC:
		return algorithmEC, nil
	case algorithmRSA:
		return algorithmRSA, nil
	default:
		return "", fmt.Errorf("Algorithm must be RSA or EC")
	}
}

func signingAlgorithm(algorithm string) string {
	if algorithm == algorithmRSA {
		return signingAlgorithmRSA
	}
	return signingAlgorithmEC
}

func privateKeyFile(name string) string {
	return name + "-private.pem"
}

func publicKeyFile(name string) string {
	return name + "-public.pem"
}

// keyName normalizes and validates NAME.
func keyName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))

	if !keyNamePattern.MatchString(name) {
		return "", fmt.Errorf("Invalid name: %s", raw)
	}

	return name, nil
}

// shopName returns the subdomain of raw, which may be given as a full
// myshopify.com domain or as the subdomain alone.
func shopName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))

	if i := strings.IndexByte(name, '.'); i >= 0 {
		name = name[:i]
	}

	if !keyNamePattern.MatchString(name) {
		return "", fmt.Errorf("Invalid shop: %s", raw)
	}

	return name, nil
}

func privateKeyPath(name, override string) string {
	if override != "" {
		return override
	}

	return privateKeyFile(name)
}

func runOpenSSL(args ...string) error {
	out, err := exec.Command("openssl", args...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%s: %s", err, msg)
		}
		return err
	}
	return nil
}

func generateKeyPair(name, algorithm string) error {
	privateFile := privateKeyFile(name)

	args := []string{"genpkey"}
	switch algorithm {
	case algorithmRSA:
		args = append(args, "-algorithm", "RSA", "-pkeyopt", fmt.Sprintf("rsa_keygen_bits:%d", rsaKeyBits))
	case algorithmEC:
		// named_curve is required: LibreSSL (macOS) defaults to explicit
		// parameters, which Go's x509 package cannot parse.
		args = append(args, "-algorithm", "EC",
			"-pkeyopt", "ec_paramgen_curve:"+ecCurve,
			"-pkeyopt", "ec_param_enc:named_curve")
	default:
		return fmt.Errorf("Unsupported algorithm: %s", algorithm)
	}
	args = append(args, "-out", privateFile)

	if err := runOpenSSL(args...); err != nil {
		return fmt.Errorf("Cannot generate private key: %s", err)
	}

	// openssl creates the file with the process umask. The private key must
	// not be readable by other users.
	if err := os.Chmod(privateFile, 0600); err != nil {
		return fmt.Errorf("Cannot secure private key: %s", err)
	}

	if err := runOpenSSL("pkey", "-in", privateFile, "-pubout", "-out", publicKeyFile(name)); err != nil {
		return fmt.Errorf("Cannot generate public key: %s", err)
	}

	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// ensureKeyPair generates the key pair, or fails if either key file already
// exists. force regenerates and replaces the existing pair.
func ensureKeyPair(name, algorithm string, force bool) error {
	privateFile := privateKeyFile(name)
	publicFile := publicKeyFile(name)

	if !force && (fileExists(privateFile) || fileExists(publicFile)) {
		return fmt.Errorf("Key pair already exists (%s, %s); use --force to regenerate", privateFile, publicFile)
	}

	return generateKeyPair(name, algorithm)
}

func loadPublicKey(path string) (crypto.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("Cannot read public key: %s", err)
	}

	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("Cannot parse public key: no PEM block found")
	}

	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("Cannot parse public key: %s", err)
	}

	return key, nil
}

func publicJWK(publicKey crypto.PublicKey, kid, algorithm string) ([]byte, error) {
	key, err := jwk.FromRaw(publicKey)
	if err != nil {
		return nil, fmt.Errorf("Cannot export JWK: %s", err)
	}

	if err := key.Set(jwk.KeyIDKey, kid); err != nil {
		return nil, fmt.Errorf("Cannot export JWK: %s", err)
	}
	if err := key.Set(jwk.AlgorithmKey, signingAlgorithm(algorithm)); err != nil {
		return nil, fmt.Errorf("Cannot export JWK: %s", err)
	}
	if err := key.Set(jwk.KeyUsageKey, jwk.ForSignature); err != nil {
		return nil, fmt.Errorf("Cannot export JWK: %s", err)
	}

	data, err := json.MarshalIndent(key, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("Cannot export JWK: %s", err)
	}

	return data, nil
}

func createAction(c *cli.Context) error {
	if c.Args().Len() == 0 {
		return fmt.Errorf("You must supply a name")
	}

	name, err := keyName(c.Args().Get(0))
	if err != nil {
		return err
	}

	algorithm, err := keyAlgorithm(c.String("algorithm"))
	if err != nil {
		return err
	}

	if err := ensureKeyPair(name, algorithm, c.Bool("force")); err != nil {
		return err
	}

	kid := c.String("kid")
	if kid == "" {
		kid = name
	}

	publicKey, err := loadPublicKey(publicKeyFile(name))
	if err != nil {
		return err
	}

	jwkJSON, err := publicJWK(publicKey, kid, algorithm)
	if err != nil {
		return err
	}

	fmt.Printf("Private key: %s\n", privateKeyFile(name))
	fmt.Printf("Public key: %s\n", publicKeyFile(name))
	fmt.Printf("\nPublic JWK:\n%s\n", jwkJSON)

	return nil
}

func loadPrivateKey(path string) (crypto.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("Cannot read private key: %s", err)
	}

	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("Cannot parse private key: no PEM block found")
	}

	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return key, nil
	}

	return nil, fmt.Errorf("Cannot parse private key: must be a PEM encoded RSA or EC private key")
}

func assertionAlgorithm(key crypto.PrivateKey) (jwa.SignatureAlgorithm, error) {
	switch key := key.(type) {
	case *rsa.PrivateKey:
		return jwa.RS256, nil
	case *ecdsa.PrivateKey:
		if key.Curve == elliptic.P256() {
			return jwa.ES256, nil
		}
	}

	return "", fmt.Errorf("Unsupported private key: must be an RSA or P-256 EC key")
}

// randomID returns a random RFC 4122 version 4 UUID, used as the assertion's
// jti claim. Shopify accepts each jti only once per app across all stores.
func randomID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}

	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16]), nil
}

// clientAssertion returns a signed JWT for Shopify's client credentials grant.
func clientAssertion(key crypto.PrivateKey, kid, clientID, shop string, now time.Time) ([]byte, error) {
	algorithm, err := assertionAlgorithm(key)
	if err != nil {
		return nil, err
	}

	jti, err := randomID()
	if err != nil {
		return nil, fmt.Errorf("Cannot create client assertion: %s", err)
	}

	claims, err := jwt.NewBuilder().
		Issuer(clientID).
		Subject(clientID).
		Audience([]string{fmt.Sprintf(tokenEndpoint, shop)}).
		IssuedAt(now).
		Expiration(now.Add(assertionLifetime)).
		JwtID(jti).
		Build()
	if err != nil {
		return nil, fmt.Errorf("Cannot create client assertion: %s", err)
	}

	// Shopify requires "aud" as a single string; jwx serializes audiences as
	// an array unless flattening is enabled.
	claims.Options().Enable(jwt.FlattenAudience)

	jwkKey, err := jwk.FromRaw(key)
	if err != nil {
		return nil, fmt.Errorf("Cannot create client assertion: %s", err)
	}
	if err := jwkKey.Set(jwk.KeyIDKey, kid); err != nil {
		return nil, fmt.Errorf("Cannot create client assertion: %s", err)
	}

	assertion, err := jwt.Sign(claims, jwt.WithKey(algorithm, jwkKey))
	if err != nil {
		return nil, fmt.Errorf("Cannot sign client assertion: %s", err)
	}

	return assertion, nil
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	Scope       string `json:"scope"`
	ExpiresIn   int    `json:"expires_in"`

	raw []byte
}

func requestAccessToken(shop, clientID, version string, assertion []byte) (*tokenResponse, error) {
	endpoint := fmt.Sprintf(tokenEndpoint, shop)

	form := url.Values{
		"grant_type":            {"client_credentials"},
		"client_id":             {clientID},
		"client_assertion_type": {clientAssertionType},
		"client_assertion":      {string(assertion)},
	}

	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("Cannot create token request: %s", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", fmt.Sprintf("Shopify Dev Tools (sdt v%s)", version))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Token request failed: %s", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Cannot read token response: %s", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Token request failed with HTTP response code %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	result := tokenResponse{raw: body}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("Cannot parse token response: %s", err)
	}
	if result.AccessToken == "" {
		return nil, fmt.Errorf("Token response contains no access token: %s", strings.TrimSpace(string(body)))
	}

	return &result, nil
}

func generateAction(c *cli.Context) error {
	if c.Args().Len() != 2 {
		return fmt.Errorf("You must supply SHOP and CLIENT_ID")
	}

	shop, err := shopName(c.Args().Get(0))
	if err != nil {
		return err
	}

	clientID := strings.TrimSpace(c.Args().Get(1))
	if clientID == "" {
		return fmt.Errorf("You must supply CLIENT_ID")
	}

	key, err := loadPrivateKey(privateKeyPath(shop, c.String("private-key")))
	if err != nil {
		return err
	}

	kid := c.String("key")
	if kid == "" {
		kid = shop
	}

	assertion, err := clientAssertion(key, kid, clientID, shop, time.Now())
	if err != nil {
		return err
	}

	response, err := requestAccessToken(shop, clientID, c.App.Version, assertion)
	if err != nil {
		return err
	}

	if c.Bool("json") {
		fmt.Println(string(response.raw))
		return nil
	}

	expiresAt := time.Now().Add(time.Duration(response.ExpiresIn) * time.Second)

	t := tabby.New()
	t.AddLine("Access Token:", response.AccessToken)
	t.AddLine("Expires:", fmt.Sprintf("%s (%d)", expiresAt.Format(time.RFC3339), response.ExpiresIn))
	t.AddLine("Scope:", response.Scope)
	t.Print()

	return nil
}

// loadVerificationKey returns the public key in path, which may hold either a
// public key or a private key.
func loadVerificationKey(path string) (crypto.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("Cannot read key: %s", err)
	}

	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("Cannot parse key: no PEM block found")
	}

	if key, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		return key, nil
	}
	if key, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return key, nil
	}

	key, err := loadPrivateKey(path)
	if err != nil {
		return nil, fmt.Errorf("Cannot parse key: must be a PEM encoded public or private RSA or EC key")
	}

	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("Unsupported private key: must be an RSA or EC key")
	}

	return signer.Public(), nil
}

// decodeThumbprint decodes a hex or base64 encoded SHA-256 thumbprint.
func decodeThumbprint(raw string) ([]byte, error) {
	thumbprint := strings.TrimSpace(raw)

	if decoded, err := hex.DecodeString(thumbprint); err == nil && len(decoded) == sha256.Size {
		return decoded, nil
	}

	encodings := []*base64.Encoding{
		base64.RawURLEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.StdEncoding,
	}
	for _, enc := range encodings {
		if decoded, err := enc.DecodeString(thumbprint); err == nil && len(decoded) == sha256.Size {
			return decoded, nil
		}
	}

	return nil, fmt.Errorf("Invalid thumbprint: must be a hex or base64 encoded SHA-256 digest")
}

// keyThumbprint returns the RFC 7638 thumbprint of key's public key.
func keyThumbprint(key crypto.PublicKey) ([]byte, error) {
	jwkKey, err := jwk.FromRaw(key)
	if err != nil {
		return nil, fmt.Errorf("Cannot compute thumbprint: %s", err)
	}

	thumbprint, err := jwkKey.Thumbprint(crypto.SHA256)
	if err != nil {
		return nil, fmt.Errorf("Cannot compute thumbprint: %s", err)
	}

	return thumbprint, nil
}

func verifyKey(thumbprint []byte, path string) error {
	key, err := loadVerificationKey(path)
	if err != nil {
		return err
	}

	actual, err := keyThumbprint(key)
	if err != nil {
		return err
	}

	if subtle.ConstantTimeCompare(thumbprint, actual) != 1 {
		return fmt.Errorf("Key does not match thumbprint")
	}

	return nil
}

func verifyAction(c *cli.Context) error {
	if c.Args().Len() != 2 {
		return fmt.Errorf("You must supply THUMBPRINT and KEY")
	}

	thumbprint, err := decodeThumbprint(c.Args().Get(0))
	if err != nil {
		return err
	}

	if err := verifyKey(thumbprint, c.Args().Get(1)); err != nil {
		return err
	}

	fmt.Println("Key matches thumbprint")

	return nil
}

func init() {
	createFlags := []cli.Flag{
		&cli.StringFlag{
			Name:    "algorithm",
			Aliases: []string{"a"},
			Value:   algorithmEC,
			Usage:   "Key algorithm: RSA or EC",
		},
		&cli.StringFlag{
			Name:    "kid",
			Aliases: []string{"k"},
			Usage:   "Key ID used in the JWK; defaults to NAME",
		},
		&cli.BoolFlag{
			Name:    "force",
			Aliases: []string{"f"},
			Usage:   "Regenerate the key pair even if it already exists",
		},
	}

	Cmd = cli.Command{
		Name:  "app",
		Usage: "App utilities",
		Subcommands: []*cli.Command{
			{
				Name:  "token",
				Usage: "App token utilities",
				Subcommands: []*cli.Command{
					{
						Name:      "create",
						ArgsUsage: "NAME",
						Aliases:   []string{"c"},
						Flags:     createFlags,
						Action:    createAction,
						Usage:     "Create an app key pair and public JWK",
					},
					{
						Name:      "generate",
						ArgsUsage: "SHOP CLIENT_ID",
						Flags: []cli.Flag{
							&cli.StringFlag{
								Name:    "key",
								Aliases: []string{"k"},
								Usage:   "Key ID used in the client assertion; defaults to SHOP's subdomain",
							},
							&cli.StringFlag{
								Name:    "private-key",
								Aliases: []string{"p"},
								Usage:   "Private key file; defaults to SHOP-private.pem",
							},
							&cli.BoolFlag{
								Name:    "json",
								Aliases: []string{"j"},
								Usage:   "Output the raw token response as JSON",
							},
						},
						Action: generateAction,
						Usage:  "Generate an app-only access token",
					},
					{
						Name:      "verify",
						ArgsUsage: "THUMBPRINT KEY",
						Action:    verifyAction,
						Usage:     "Verify a public or private key matches a JWK thumbprint",
					},
				},
			},
		},
	}
}
