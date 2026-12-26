// certificates.go gathers the certificates that programs in a tent trust when an entry says trust.

package cli

import (
	"errors"
	"io/fs"
	"os"
	"slices"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/proxy"
)

// machineCertificates holds where the kinds of Linux keep the certificates that the machine trusts, all in one file.
var machineCertificates = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/ca-bundle.pem",
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
	"/etc/ssl/cert.pem",
}

// certificatesFor returns the certificates of the machine and that of the camp in campFolder.
// It returns none when no entry of list needs them.
func certificatesFor(list place.List, campFolder string) ([]byte, error) {
	if !slices.ContainsFunc(list.Entries, func(entry place.Entry) bool { return entry.Trust != "" }) {
		return nil, nil
	}
	own, err := proxy.CampCertificate(campFolder)
	if err != nil {
		return nil, err
	}
	for _, path := range machineCertificates {
		content, err := os.ReadFile(path)
		if err == nil {
			// The file of the machine need not end in a whole line.
			return slices.Concat(content, []byte("\n"), own), nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return nil, errors.New("this machine has no file with the certificates it trusts, which an entry with trust needs: " +
		"install the package ca-certificates")
}
