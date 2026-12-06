package mysql

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBuildConfig_SSLModes(t *testing.T) {
	ca := writeTestCA(t)

	disable := mustConfig(t, map[string]string{"sslmode": "disable"})
	if disable.TLSConfig != "false" || disable.TLS != nil {
		t.Errorf("disable: TLSConfig=%q TLS=%v", disable.TLSConfig, disable.TLS)
	}

	prefer := mustConfig(t, map[string]string{"sslmode": "prefer"})
	if prefer.TLSConfig != "preferred" || !prefer.AllowFallbackToPlaintext {
		t.Errorf("prefer: TLSConfig=%q fallback=%v", prefer.TLSConfig, prefer.AllowFallbackToPlaintext)
	}

	require := mustConfig(t, map[string]string{"sslmode": "require"})
	if require.TLS == nil || !require.TLS.InsecureSkipVerify || require.AllowFallbackToPlaintext {
		t.Errorf("require: must encrypt without fallback and without verification, got %+v", require.TLS)
	}

	verifyCA := mustConfig(t, map[string]string{"sslmode": "verify-ca", "sslrootcert": ca})
	if verifyCA.TLS == nil || verifyCA.TLS.VerifyConnection == nil || verifyCA.TLS.RootCAs == nil {
		t.Errorf("verify-ca: expected a chain check against sslrootcert, got %+v", verifyCA.TLS)
	}

	verifyFull := mustConfig(t, map[string]string{"sslmode": "verify-full", "host": "db.example.com", "sslrootcert": ca})
	if verifyFull.TLS == nil || verifyFull.TLS.InsecureSkipVerify || verifyFull.TLS.ServerName != "db.example.com" || verifyFull.TLS.RootCAs == nil {
		t.Errorf("verify-full: expected hostname and CA verification, got %+v", verifyFull.TLS)
	}

	// Without sslrootcert, verify-full uses the system's trusted CAs.
	system := mustConfig(t, map[string]string{"sslmode": "verify-full", "host": "db.example.com"})
	if system.TLS == nil || system.TLS.RootCAs != nil || system.TLS.ServerName != "db.example.com" {
		t.Errorf("verify-full without sslrootcert: %+v", system.TLS)
	}
}

func TestBuildConfig_SSLErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"unknown mode":     {"sslmode": "verify"},
		"missing CA file":  {"sslmode": "verify-full", "sslrootcert": filepath.Join(t.TempDir(), "nope.pem")},
		"CA file not PEM":  {"sslmode": "verify-full", "sslrootcert": writeFile(t, "not a certificate")},
		"cert without key": {"sslmode": "require", "sslcert": "client.crt"},
	}
	for name, cfg := range cases {
		if _, err := buildConfig(cfg); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// writeTestCA writes a self-signed CA certificate and returns its path.
func writeTestCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "cadabra test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return writeFile(t, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file.pem")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
