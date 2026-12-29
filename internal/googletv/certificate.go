package googletv

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"time"
)

// NewCertificate makes the certificate the TVs will know this computer by. The protocol needs RSA: the code on the TV is
// worked out from the two keys' numbers. It says nothing about the computer or the bar.
func NewCertificate() (certificate, key string, err error) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		return "", "", err
	}
	template := &x509.Certificate{
		SerialNumber: serial.Add(serial, big.NewInt(1)),
		Subject:      pkix.Name{CommonName: "barbox-tv"},
		DNSNames:     []string{"barbox-tv"},
		NotBefore:    time.Now().Add(-24 * time.Hour), // a TV's clock may be behind
		NotAfter:     time.Now().AddDate(10, 0, 0),
		// It signs itself, and says so: this is the shape that TVs are known to take.
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, private.Public(), private)
	if err != nil {
		return "", "", err
	}
	rawKey, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rawKey})), nil
}

// ParseCertificate reads what NewCertificate made.
func ParseCertificate(certificate, key string) (tls.Certificate, error) {
	return tls.X509KeyPair([]byte(certificate), []byte(key))
}
