// SPDX-License-Identifier: MIT
//
// Xiaomi camera crypto functions adapted from go2rtc (https://github.com/AlexxIT/go2rtc)
// Copyright (c) go2rtc contributors
// Licensed under the MIT License.

package xiaomi

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"golang.org/x/crypto/chacha20"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/nacl/box"
	"golang.org/x/crypto/salsa20/salsa"
)

func GenerateKey() ([]byte, []byte, error) {
	public, private, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	return public[:], private[:], err
}

func CalcSharedKey(devicePublicB64, clientPrivateB64 string) ([]byte, error) {
	// Both args are hex-encoded 32-byte X25519 keys. Reject missing or
	// malformed keys before touching the curve: hex.Decode would otherwise
	// leave a partially-filled array, including the all-zero key.
	devicePub, err := hex.DecodeString(devicePublicB64)
	if err != nil {
		return nil, err
	}
	clientPriv, err := hex.DecodeString(clientPrivateB64)
	if err != nil {
		return nil, err
	}
	if len(devicePub) != 32 || len(clientPriv) != 32 {
		return nil, fmt.Errorf("invalid key length: device public %d bytes, client private %d bytes (want 32 each)", len(devicePub), len(clientPriv))
	}

	// Same derivation as box.Precompute (X25519 + HSalsa20 with a zero nonce),
	// but box.Precompute panics on a low-order peer point since x/crypto
	// v0.61 — a malformed device key must surface as an error here, not take
	// the process down.
	shared, err := curve25519.X25519(clientPriv, devicePub)
	if err != nil {
		return nil, fmt.Errorf("compute shared key: %w", err)
	}
	var sharedKey [32]byte
	copy(sharedKey[:], shared)
	salsa.HSalsa20(&sharedKey, &[16]byte{}, &sharedKey, &salsa.Sigma)
	return sharedKey[:], nil
}

func Encode(src, key32 []byte) ([]byte, error) {
	dst := make([]byte, len(src)+8)
	if _, err := rand.Read(dst[:8]); err != nil {
		return nil, err
	}
	nonce12 := make([]byte, 12)
	copy(nonce12[4:], dst[:8])
	c, err := chacha20.NewUnauthenticatedCipher(key32, nonce12)
	if err != nil {
		return nil, err
	}
	c.XORKeyStream(dst[8:], src)
	return dst, nil
}

func Decode(src, key32 []byte) ([]byte, error) {
	return DecodeNonce(src[8:], src[:8], key32)
}

func DecodeNonce(src, nonce8, key32 []byte) ([]byte, error) {
	nonce12 := make([]byte, 12)
	copy(nonce12[4:], nonce8)
	c, err := chacha20.NewUnauthenticatedCipher(key32, nonce12)
	if err != nil {
		return nil, err
	}
	dst := make([]byte, len(src))
	c.XORKeyStream(dst, src)
	return dst, nil
}
