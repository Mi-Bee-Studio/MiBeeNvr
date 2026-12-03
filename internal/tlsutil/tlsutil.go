// Package tlsutil mints the self-signed certificate that turns a plain-HTTP
// deployment into a secure context (#1215). Browsers only expose
// VideoDecoder/AudioDecoder, Service Workers and SharedArrayBuffer over
// https:// or localhost, so a LAN-only NVR with no domain needs a cert whose
// SANs are IP addresses.
package tlsutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrCertExists is returned when a certificate is already present and the
// caller did not ask to overwrite it (uploaded certificates must never be
// clobbered by a stray click).
var ErrCertExists = errors.New("certificate already exists")

// Validity is the Apple-platform ceiling for self-signed server certs.
const Validity = 825 * 24 * time.Hour

// Info describes a generated (or existing) certificate for the UI.
type Info struct {
	CertPath    string   `json:"cert_path"`
	KeyPath     string   `json:"key_path"`
	CommonName  string   `json:"common_name"`
	SANs        []string `json:"sans"`
	NotBefore   string   `json:"not_before"`
	NotAfter    string   `json:"not_after"`
	Fingerprint string   `json:"sha256_fingerprint"`
}

// LocalHosts returns every address the NVR is reachable at from the LAN:
// all non-loopback interface addresses plus the loopback names. Hostnames
// are added by the caller (the extra-hosts field in the UI).
func LocalHosts() []string {
	set := map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				var ip net.IP
				switch v := a.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
					continue
				}
				set[ip.String()] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for h := range set {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

// GenerateSelfSigned writes cert.pem (0644) and key.pem (0600) under dir.
// hosts may contain IPs and DNS names; invalid entries are rejected so a
// typo cannot silently produce a certificate that no browser accepts.
func GenerateSelfSigned(dir string, hosts []string, overwrite bool) (Info, error) {
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if !overwrite {
		if _, err := os.Stat(certPath); err == nil {
			return Info{}, ErrCertExists
		}
	}
	dns, ips, err := splitHosts(hosts)
	if err != nil {
		return Info{}, err
	}
	if len(dns) == 0 && len(ips) == 0 {
		return Info{}, errors.New("at least one host is required")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Info{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return Info{}, err
	}
	cn := dns[0]
	if cn == "" && len(ips) > 0 {
		cn = ips[0].String()
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"MiBee NVR (self-signed)"}},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(Validity),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              dns,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return Info{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Info{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return Info{}, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return Info{}, err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return Info{}, err
	}
	sum := sha256.Sum256(der)
	sans := append([]string{}, dns...)
	for _, ip := range ips {
		sans = append(sans, ip.String())
	}
	return Info{
		CertPath:    certPath,
		KeyPath:     keyPath,
		CommonName:  cn,
		SANs:        sans,
		NotBefore:   tmpl.NotBefore.UTC().Format(time.RFC3339),
		NotAfter:    tmpl.NotAfter.UTC().Format(time.RFC3339),
		Fingerprint: hex.EncodeToString(sum[:]),
	}, nil
}

func splitHosts(hosts []string) (dns []string, ips []net.IP, err error) {
	seen := map[string]bool{}
	for _, raw := range hosts {
		h := strings.TrimSpace(raw)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		if ip := net.ParseIP(h); ip != nil {
			ips = append(ips, ip)
			continue
		}
		if strings.ContainsAny(h, " /:\\") {
			return nil, nil, fmt.Errorf("invalid host %q", raw)
		}
		dns = append(dns, h)
	}
	return dns, ips, nil
}

// Describe reads an existing PEM certificate and returns the same summary the
// UI shows after generation.
func Describe(certPath string) (Info, error) {
	raw, err := os.ReadFile(certPath)
	if err != nil {
		return Info{}, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return Info{}, errors.New("not a PEM certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return Info{}, err
	}
	sum := sha256.Sum256(cert.Raw)
	sans := append([]string{}, cert.DNSNames...)
	for _, ip := range cert.IPAddresses {
		sans = append(sans, ip.String())
	}
	return Info{
		CertPath:    certPath,
		KeyPath:     filepath.Join(filepath.Dir(certPath), "key.pem"),
		CommonName:  cert.Subject.CommonName,
		SANs:        sans,
		NotBefore:   cert.NotBefore.UTC().Format(time.RFC3339),
		NotAfter:    cert.NotAfter.UTC().Format(time.RFC3339),
		Fingerprint: hex.EncodeToString(sum[:]),
	}, nil
}
