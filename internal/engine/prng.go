package engine

import (
	"crypto/rand"
	"encoding/hex"
	"math"

	"github.com/nacusiancii/billingproof/internal/provider"
)

// TenantIDs aliases provider.TenantIDs for callers in package engine.
type TenantIDs = provider.TenantIDs

// RNG implements the Mulberry32 deterministic PRNG, bit-compatible with JS.
type RNG struct {
	state uint32
}

func NewRNG(seed uint32) *RNG {
	return &RNG{state: seed}
}

func (r *RNG) Float64() float64 {
	r.state += 0x6d2b79f5
	t := (r.state ^ (r.state >> 15)) * (1 | r.state)
	t = (t + (t^(t>>7))*(61|t)) ^ t
	return float64(t^(t>>14)) / 4294967296.0
}

func (r *RNG) Intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(math.Floor(r.Float64() * float64(n)))
}

func randHexBytes(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func RandomSeed(minVal, maxVal uint32) uint32 {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	span := maxVal - minVal + 1
	return minVal + (n % span)
}
