// authority.go holds the certificate authority of a camp, which vouches for the proxy in the tents of that camp alone.
// Its private key never leaves the camp's folder and the proxy. The certificate has a file of its own there too.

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

// The names of the files of the authority in the camp's folder.
const (
	// authorityFile holds the private key and the certificate.
	authorityFile = "authority.pem"
	// certificateFile holds the certificate alone.
	certificateFile = "certificate.pem"
)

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
// It writes the certificate in the certificateFile.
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
	certificate := pem.EncodeToMemory(&pem.Block{Type: certificateType, Bytes: pair.Certificate[0]})
	if err := writeWhole(filepath.Join(campFolder, certificateFile), certificate); err != nil {
		return nil, err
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
	return content, writeWhole(path, content)
}

// writeWhole writes content in the file at path, which only the user can read.
// The file has either its old content or all of the new one, whatever happens meanwhile.
func writeWhole(path string, content []byte) error {
	unfinished := path + ".new"
	if err := os.WriteFile(unfinished, content, 0o600); err != nil {
		return err
	}
	return os.Rename(unfinished, path)
}

// CampCertificate returns the certificate of the authority of the camp in campFolder, as text.
// The camp daemon must have been started. The private key is not read.
func CampCertificate(campFolder string) ([]byte, error) {
	return os.ReadFile(filepath.Join(campFolder, certificateFile))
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
