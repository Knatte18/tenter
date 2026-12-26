// authority.go holds the certificate authority of a camp, which vouches for the proxy in the tents of that camp alone.
// Its private key never leaves the camp's folder and the program of the camp.

package proxy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// authorityFile is the name of the file in the camp's folder that holds the private key and the certificate.
const authorityFile = "authority.pem"

// The types of the parts of the authorityFile.
const (
	certificateType = "CERTIFICATE"
	privateKeyType  = "PRIVATE KEY"
)

// day is subtracted from the start of each certificate, for a clock that is set back a little.
const day = 24 * time.Hour

// authority signs certificates that hold in the tents of one camp.
type authority struct {
	pair tls.Certificate
	// serverKey is the private key of every certificate that it signs.
	serverKey *ecdsa.PrivateKey
}

// openAuthority returns the certificate authority of the camp in campFolder, and makes it when there is none.
func openAuthority(campFolder string) (*authority, error) {
	path := filepath.Join(campFolder, authorityFile)
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		content, err = makeAuthority(path)
	}
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(content, content)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read: %w", path, err)
	}
	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return &authority{pair: pair, serverKey: serverKey}, err
}

// makeAuthority makes a certificate authority in the file at path, and returns what the file holds.
func makeAuthority(path string) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	const years = 10
	template := &x509.Certificate{
		Subject:               pkix.Name{CommonName: "tenter, for the tents of one camp"},
		NotBefore:             time.Now().Add(-day),
		NotAfter:              time.Now().AddDate(years, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	content := append(pem.EncodeToMemory(&pem.Block{Type: privateKeyType, Bytes: private}),
		pem.EncodeToMemory(&pem.Block{Type: certificateType, Bytes: certificate})...)
	// The file gets its name only when it is whole, so that a program that was killed leaves none that cannot be read.
	unfinished := path + ".new"
	if err := os.WriteFile(unfinished, content, 0o600); err != nil {
		return nil, err
	}
	return content, os.Rename(unfinished, path)
}

// CampCertificate returns the certificate of the authority of the camp in campFolder, as text.
// It leaves out the private key.
// The program of the camp must have been started.
func CampCertificate(campFolder string) ([]byte, error) {
	path := filepath.Join(campFolder, authorityFile)
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for {
		var block *pem.Block
		if block, content = pem.Decode(content); block == nil {
			return nil, fmt.Errorf("%s holds no certificate", path)
		} else if block.Type == certificateType {
			return pem.EncodeToMemory(block), nil
		}
	}
}

// certificateFor returns a new certificate for the server called host.
func (camp *authority) certificateFor(host string) (*tls.Certificate, error) {
	const daysValid = 30
	template := &x509.Certificate{
		Subject:     pkix.Name{CommonName: host},
		DNSNames:    []string{host},
		NotBefore:   time.Now().Add(-day),
		NotAfter:    time.Now().Add(daysValid * day),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	signed, err := x509.CreateCertificate(rand.Reader, template, camp.pair.Leaf, &camp.serverKey.PublicKey, camp.pair.PrivateKey)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{signed}, PrivateKey: camp.serverKey}, nil
}
