/*
Copyright 2026 The HAMi Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package checkpointtest has test helpers for drivers that define a
// checkpoint.Extension.
package checkpointtest

import (
	"bytes"
	"encoding/json"
	"regexp"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	"github.com/Project-HAMi/dra-lib/checkpoint"
)

// slowQuantity matches quantities with a large negative exponent, for which
// k8s.io/apimachinery's resource.ParseQuantity does not finish in practice.
var slowQuantity = regexp.MustCompile(`[eE]-0*[0-9]{6,}`)

const fuzzClaim = types.UID("fuzz-claim")

// FuzzExtension fuzzes an extension with arbitrary payloads, starting from
// seeds (the driver's fixtures). For every input:
//   - each codec must not panic, and a payload it decodes must encode, and
//     decode and encode again to the same bytes;
//   - the migrations from every older version must not panic, must keep the
//     number of device payloads, and what they produce is checked like a
//     payload;
//   - each legacy reader must not panic, and the state it returns must encode
//     with the codecs and round-trip.
func FuzzExtension[N, C, D any](f *testing.F, ext checkpoint.Extension[N, C, D], seeds ...[]byte) {
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if slowQuantity.Match(data) {
			return
		}
		roundTrip(t, ext.Node, data, "node")
		roundTrip(t, ext.Claim, data, "claim")
		roundTrip(t, ext.Device, data, "device")
		for from := 1; from < ext.Version; from++ {
			migrate(t, ext, from, data)
		}
		for i, read := range ext.Legacy {
			cp, err := read(data)
			if err != nil {
				continue
			}
			if cp == nil {
				t.Fatalf("legacy reader %d returned no checkpoint and no error", i)
			}
			if cp.Node != nil {
				roundTrip(t, ext.Node, encode(t, ext.Node, cp.Node, "legacy node"), "legacy node")
			}
			for uid, c := range cp.Claims {
				if c != nil {
					roundTrip(t, ext.Claim, encode(t, ext.Claim, c, "legacy claim "+string(uid)), "legacy claim")
				}
			}
			for uid, devices := range cp.Devices {
				for _, d := range devices {
					if d != nil {
						roundTrip(t, ext.Device, encode(t, ext.Device, d, "legacy device of "+string(uid)), "legacy device")
					}
				}
			}
		}
	})
}

func migrate[N, C, D any](t *testing.T, ext checkpoint.Extension[N, C, D], from int, data []byte) {
	t.Helper()
	raw := checkpoint.RawPayloads{
		Node:    clone(data),
		Claims:  map[types.UID]json.RawMessage{fuzzClaim: clone(data)},
		Devices: map[types.UID][]json.RawMessage{fuzzClaim: {clone(data), nil}},
	}
	for v := from; v < ext.Version; v++ {
		if err := ext.Migrations[v](&raw); err != nil {
			return
		}
	}
	if n := len(raw.Devices[fuzzClaim]); n != 2 {
		t.Fatalf("migrations from version %d turned 2 device payloads into %d", from, n)
	}
	if len(raw.Node) > 0 {
		roundTrip(t, ext.Node, raw.Node, "migrated node")
	}
	if c := raw.Claims[fuzzClaim]; len(c) > 0 {
		roundTrip(t, ext.Claim, c, "migrated claim")
	}
	for _, d := range raw.Devices[fuzzClaim] {
		if len(d) > 0 {
			roundTrip(t, ext.Device, d, "migrated device")
		}
	}
}

func roundTrip[T any](t *testing.T, codec checkpoint.Codec[T], data []byte, what string) {
	t.Helper()
	if codec == nil {
		return
	}
	v, err := codec.Decode(data)
	if err != nil {
		return
	}
	once := encode(t, codec, v, what)
	again, err := codec.Decode(once)
	if err != nil {
		t.Fatalf("decode the encoded %s payload: %v\n%s", what, err, once)
	}
	twice := encode(t, codec, again, what)
	if !bytes.Equal(once, twice) {
		t.Fatalf("%s payload changed in a round trip:\n%s\n%s", what, once, twice)
	}
}

func encode[T any](t *testing.T, codec checkpoint.Codec[T], v *T, what string) json.RawMessage {
	t.Helper()
	if codec == nil {
		t.Fatalf("%s has state but the extension has no codec for it", what)
	}
	data, err := codec.Encode(v)
	if err != nil {
		t.Fatalf("encode %s payload: %v", what, err)
	}
	return data
}

func clone(data []byte) json.RawMessage {
	return append(json.RawMessage(nil), data...)
}
