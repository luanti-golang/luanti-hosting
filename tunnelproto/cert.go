// Package tunnelproto is the shared wire format of the tunnel between a node
// (its relay-clients, or an old agent) and its relay: self-signed
// certificates pinned by fingerprint, the TLS settings of both sides with the
// protocol version negotiated by ALPN, the hello the relay sends after the
// handshake, the claim a v2 client answers with, the header of each
// multiplexed stream and the authenticated UDP datagrams.
package tunnelproto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Fingerprint is the lowercase hex SHA-256 of a DER certificate, the form the
// manager stores and passes on.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// NormalizeFingerprint lowercases a fingerprint and drops colons.
func NormalizeFingerprint(fp string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(fp), ":", ""))
}

// GenerateCert creates a self-signed ECDSA P-256 certificate. Its subject and
// lifetime do not matter: the peer pins the fingerprint and checks nothing else.
func GenerateCert(commonName string) (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(100, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// LoadCert reads the key and certificate LoadOrCreateCert wrote, without
// creating them: the relay-client gets the node's file read-only.
func LoadCert(path string) (*tls.Certificate, string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	cert, err := tls.X509KeyPair(b, b)
	if err != nil {
		return nil, "", fmt.Errorf("corrupt tunnel key file %s: %w", path, err)
	}
	return &cert, Fingerprint(cert.Certificate[0]), nil
}

// LoadOrCreateCert reads the key and certificate from path (one PEM file with
// both), or generates them and writes the file readable by its owner only.
// The fingerprint stays the same for as long as the file exists.
func LoadOrCreateCert(path, commonName string) (*tls.Certificate, string, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		cert, err := tls.X509KeyPair(b, b)
		if err != nil {
			return nil, "", fmt.Errorf("corrupt tunnel key file %s (delete it to create a new one): %w", path, err)
		}
		return &cert, Fingerprint(cert.Certificate[0]), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}

	cert, err := GenerateCert(commonName)
	if err != nil {
		return nil, "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(cert.PrivateKey.(*ecdsa.PrivateKey))
	if err != nil {
		return nil, "", err
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	data = append(data, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})...)
	if err = writeFileAtomic(path, data); err != nil {
		return nil, "", err
	}
	return cert, Fingerprint(cert.Certificate[0]), nil
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tunnel-key-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// peerFingerprint returns the fingerprint of the leaf certificate the peer sent.
func peerFingerprint(rawCerts [][]byte) (string, error) {
	if len(rawCerts) == 0 {
		return "", errors.New("peer sent no certificate")
	}
	return Fingerprint(rawCerts[0]), nil
}

// ServerTLSConfig is the relay's side: TLS 1.3, a client certificate is
// required, and accept decides by its fingerprint whether the agent may connect.
// The relay looks the node up again by fingerprint after the handshake. It
// offers both protocol versions; a client that offers none gets v1.
func ServerTLSConfig(cert *tls.Certificate, accept func(fingerprint string) error) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{ALPNv2, ALPNv1},
		Certificates: []tls.Certificate{*cert},
		ClientAuth:   tls.RequireAnyClientCert,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			fp, err := peerFingerprint(rawCerts)
			if err != nil {
				return err
			}
			return accept(fp)
		},
	}
}

// ClientTLSConfig is the agent's side: TLS 1.3 with its own certificate, and
// the relay is accepted only if its certificate has the pinned fingerprint.
// protos are the protocol versions offered through ALPN; none means v1.
func ClientTLSConfig(cert *tls.Certificate, relayFingerprint string, protos ...string) *tls.Config {
	want := NormalizeFingerprint(relayFingerprint)
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		NextProtos:   protos,
		Certificates: []tls.Certificate{*cert},
		// the chain is not checked against a CA: the pinned fingerprint is the trust
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			fp, err := peerFingerprint(rawCerts)
			if err != nil {
				return err
			}
			if want == "" || fp != want {
				return fmt.Errorf("relay certificate %s does not match the pinned fingerprint", fp)
			}
			return nil
		},
	}
}

// PeerFingerprint returns the fingerprint of the certificate the peer of an
// established TLS connection presented.
func PeerFingerprint(cs tls.ConnectionState) string {
	if len(cs.PeerCertificates) == 0 {
		return ""
	}
	return Fingerprint(cs.PeerCertificates[0].Raw)
}
