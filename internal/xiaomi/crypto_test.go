// SPDX-License-Identifier: MIT
//
// Xiaomi camera crypto tests adapted from go2rtc (https://github.com/AlexxIT/go2rtc)
// Copyright (c) go2rtc contributors
// Licensed under the MIT License.

package xiaomi

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/nacl/box"
)

func TestGenerateKey(t *testing.T) {
	t.Helper()
	public, private, err := GenerateKey()
	require.NoError(t, err)
	require.NotNil(t, public)
	require.NotNil(t, private)
	require.Len(t, public, 32)
	require.Len(t, private, 32)
}

func TestCalcSharedKey(t *testing.T) {
	t.Helper()
	public, private, err := GenerateKey()
	require.NoError(t, err)

	publicHex := hex.EncodeToString(public)
	privateHex := hex.EncodeToString(private)

	shared, err := CalcSharedKey(publicHex, privateHex)
	require.NoError(t, err)
	require.NotNil(t, shared)
	require.Len(t, shared, 32)
}

func TestEncodeDecodeRoundtrip(t *testing.T) {
	t.Helper()
	public, private, err := GenerateKey()
	require.NoError(t, err)

	publicHex := hex.EncodeToString(public)
	privateHex := hex.EncodeToString(private)

	sharedKey, err := CalcSharedKey(publicHex, privateHex)
	require.NoError(t, err)

	plaintext := []byte("Hello Xiaomi Camera!")
	encoded, err := Encode(plaintext, sharedKey)
	require.NoError(t, err)
	require.NotEqual(t, plaintext, encoded[8:])

	decoded, err := Decode(encoded, sharedKey)
	require.NoError(t, err)
	require.Equal(t, plaintext, decoded)
}

func TestCalcSharedKeyInvalidHex(t *testing.T) {
	t.Helper()
	_, err := CalcSharedKey("not-valid-hex", "also-not-hex")
	require.Error(t, err)
}

func TestDecodeWithValidKey(t *testing.T) {
	t.Helper()
	public, private, err := GenerateKey()
	require.NoError(t, err)

	sharedKey, err := CalcSharedKey(hex.EncodeToString(public), hex.EncodeToString(private))
	require.NoError(t, err)

	// Test with empty plaintext
	encoded, err := Encode([]byte{}, sharedKey)
	require.NoError(t, err)
	require.Len(t, encoded, 8)

	decoded, err := Decode(encoded, sharedKey)
	require.NoError(t, err)
	require.Equal(t, []byte{}, decoded)
}

func TestCalcSharedKeyEmptyKeysReturnError(t *testing.T) {
	t.Helper()
	// Missing keys arrive as empty strings when the camera URL drops its
	// query values; the call must report an error rather than panic.
	shared, err := CalcSharedKey("", "")
	require.Error(t, err)
	require.Nil(t, shared)
}

func TestCalcSharedKeyLowOrderPointReturnError(t *testing.T) {
	t.Helper()
	// All-zero public key is a low-order X25519 point; the shared secret
	// would not depend on the client key, so it must be rejected.
	_, priv, err := GenerateKey()
	require.NoError(t, err)
	shared, err := CalcSharedKey(hex.EncodeToString(make([]byte, 32)), hex.EncodeToString(priv))
	require.Error(t, err)
	require.Nil(t, shared)
}

func TestCalcSharedKeyWrongLength(t *testing.T) {
	t.Helper()
	public, private, err := GenerateKey()
	require.NoError(t, err)
	// Truncated device key (31 bytes) must be rejected.
	_, err = CalcSharedKey(hex.EncodeToString(public[:31]), hex.EncodeToString(private))
	require.Error(t, err)
	// Oversized client key (33 bytes) must be rejected.
	_, err = CalcSharedKey(hex.EncodeToString(public), hex.EncodeToString(append(private, 0x01)))
	require.Error(t, err)
}

func TestCalcSharedKeyMatchesNaClBoxPrecompute(t *testing.T) {
	t.Helper()
	// The camera derives the same key with NaCl box precomputation; our
	// error-returning path must produce byte-identical output so existing
	// camera sessions keep decrypting.
	peerPub, _, err := GenerateKey()
	require.NoError(t, err)
	_, priv, err := GenerateKey()
	require.NoError(t, err)

	shared, err := CalcSharedKey(hex.EncodeToString(peerPub), hex.EncodeToString(priv))
	require.NoError(t, err)

	var peerArr, privArr, want [32]byte
	copy(peerArr[:], peerPub)
	copy(privArr[:], priv)
	box.Precompute(&want, &peerArr, &privArr)
	require.Equal(t, want[:], shared)
}
