package app

import (
	"crypto"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/urfave/cli/v2"
)

const (
	algorithmEC  = "EC"
	algorithmRSA = "RSA"

	signingAlgorithmEC  = "ES256"
	signingAlgorithmRSA = "RS256"

	rsaKeyBits = 3072
	ecCurve    = "P-256"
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

// keyName returns NAME with any myshopify.com suffix removed.
func keyName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.TrimSuffix(name, ".myshopify.com")

	if !keyNamePattern.MatchString(name) {
		return "", fmt.Errorf("Invalid name: %s", raw)
	}

	return name, nil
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
				},
			},
		},
	}
}
