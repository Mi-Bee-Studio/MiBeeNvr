package tlsutil

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateSelfSignedSANsAndPermissions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	info, err := GenerateSelfSigned(dir, []string{"192.168.1.10", "nvr.lan", "192.168.1.10"}, false)
	require.NoError(t, err)

	assert.Contains(t, info.SANs, "192.168.1.10")
	assert.Contains(t, info.SANs, "nvr.lan")
	assert.Equal(t, "nvr.lan", info.CommonName)

	raw, err := os.ReadFile(filepath.Join(dir, "cert.pem"))
	require.NoError(t, err)
	block, _ := pem.Decode(raw)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	assert.Contains(t, cert.DNSNames, "nvr.lan")
	require.Len(t, cert.IPAddresses, 1)
	assert.Equal(t, "192.168.1.10", cert.IPAddresses[0].String())
	// 825 days, allowing for the 5-minute backdate skew.
	assert.WithinDuration(t, time.Now().Add(Validity), cert.NotAfter, 10*time.Minute)
	assert.True(t, cert.IsCA, "self-signed root must be installable on clients")

	keyInfo, err := os.Stat(filepath.Join(dir, "key.pem"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), keyInfo.Mode().Perm())
	certInfo, err := os.Stat(filepath.Join(dir, "cert.pem"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), certInfo.Mode().Perm())
}

func TestGenerateSelfSignedRefusesOverwriteByDefault(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, err := GenerateSelfSigned(dir, []string{"nvr.lan"}, false)
	require.NoError(t, err)
	_, err = GenerateSelfSigned(dir, []string{"nvr.lan"}, false)
	require.ErrorIs(t, err, ErrCertExists)

	if _, err := GenerateSelfSigned(dir, []string{"other.lan"}, true); err != nil {
		t.Fatalf("overwrite should succeed: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "cert.pem"))
	require.NoError(t, err)
	block, _ := pem.Decode(raw)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	assert.Equal(t, "other.lan", cert.Subject.CommonName)
}

func TestGenerateSelfSignedRejectsBadHosts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, bad := range []string{"http://nvr.lan", "nvr lan", "a/b"} {
		_, err := GenerateSelfSigned(dir, []string{bad}, false)
		require.Error(t, err, "host %q must be rejected", bad)
	}
	_, err := GenerateSelfSigned(dir, nil, false)
	require.Error(t, err)
}

func TestLocalHostsAlwaysHasLoopback(t *testing.T) {
	t.Parallel()
	hosts := strings.Join(LocalHosts(), ",")
	assert.Contains(t, hosts, "127.0.0.1")
	assert.Contains(t, hosts, "localhost")
}

func TestDescribeRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	info, err := GenerateSelfSigned(dir, []string{"nvr.lan", "10.0.0.5"}, false)
	require.NoError(t, err)
	got, err := Describe(info.CertPath)
	require.NoError(t, err)
	assert.Equal(t, info.CommonName, got.CommonName)
	assert.Equal(t, info.Fingerprint, got.Fingerprint)
	assert.ElementsMatch(t, info.SANs, got.SANs)
}
