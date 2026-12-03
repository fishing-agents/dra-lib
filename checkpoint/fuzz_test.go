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

package checkpoint

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/types"
	cdispec "tags.cncf.io/container-device-interface/specs-go"

	apiv2 "github.com/Project-HAMi/dra-lib/api/checkpoint/v2"
)

// slowQuantity matches quantities with a large negative exponent, for which
// resource.ParseQuantity in k8s.io/apimachinery takes minutes: a JSON decode of
// "1e-2100000000" does not finish. Such inputs are skipped so the fuzz
// workers keep running.
var slowQuantity = regexp.MustCompile(`[eE]-0*[0-9]{6,}`)

var legacyFixtures = []string{"testdata/legacy-device-list.json"}

// encode is what Write puts in the file, without writing it.
func encode(s *testStore, cp *testCheckpoint) ([]byte, error) {
	defer func() { clearPayloads(cp.Core) }()
	if err := s.prepareWrite(cp); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	err := s.encoder.Encode(cp.Core, &buf)
	return buf.Bytes(), err
}

// FuzzDecode reads arbitrary bytes as a v1 or v2 checkpoint: it must not
// panic, and a checkpoint that reads must encode, and read back to the same
// encoding.
func FuzzDecode(f *testing.F) {
	s, _ := newTestStore(f)
	for _, fixture := range legacyFixtures {
		legacy, err := os.ReadFile(fixture)
		if err != nil {
			f.Fatal(err)
		}
		seed, path := newTestStore(f)
		if err := os.WriteFile(path, legacy, 0o600); err != nil {
			f.Fatal(err)
		}
		if _, err := seed.Read(); err != nil {
			f.Fatal(err)
		}
		migrated, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(migrated)
	}
	if v1File, err := os.ReadFile("testdata/v1-checkpoint.json"); err == nil {
		f.Add(v1File)
	}
	f.Add([]byte(`{"apiVersion":"` + testGroup + `/v2","kind":"Checkpoint","driverName":"` + testDriver + `"}`))
	f.Add([]byte(`{"apiVersion":"` + testGroup + `/v1","kind":"Checkpoint","driverName":"` + testDriver + `"}`))
	f.Add([]byte(`{}`))
	// A quantity for which Quantity.Cmp does not finish.
	f.Add([]byte(`{"apiVersion":"` + testGroup + `/v1","kind":"Checkpoint","driverName":"` + testDriver + `","preparedClaims":[{"uid":"a","devices":[{"device":{"poolName":"p","deviceName":"d"},"partition":{"type":"Soft","memory":"e2100000000"}}]}]}`))
	f.Add([]byte(`null`))

	f.Fuzz(func(t *testing.T, data []byte) {
		if isLegacy(data) || slowQuantity.Match(data) {
			return // FuzzLegacy covers legacy input.
		}
		first, err := s.parse(data)
		if err != nil {
			return
		}
		// Compare encoded bytes, not objects: Quantity.Cmp does not finish
		// for quantities with huge exponents.
		once, err := encode(s, first)
		if err != nil {
			t.Fatalf("encode a decoded checkpoint: %v", err)
		}
		second, err := s.parse(once)
		if err != nil {
			t.Fatalf("decode an encoded checkpoint: %v\n%s", err, once)
		}
		twice, err := encode(s, second)
		if err != nil {
			t.Fatalf("encode the round-tripped checkpoint: %v", err)
		}
		if !bytes.Equal(once, twice) {
			t.Fatalf("round trip changed the checkpoint:\n%s\n%s", once, twice)
		}
	})
}

// FuzzLegacy reads arbitrary bytes as a legacy checkpointmanager file: it
// must not panic, a bad checksum or bad JSON is an error and leaves the file
// alone, and valid input is migrated to the current format.
func FuzzLegacy(f *testing.F) {
	for _, fixture := range legacyFixtures {
		legacy, err := os.ReadFile(fixture)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(legacy)
		f.Add(bytes.Replace(legacy, []byte(`"pool_name":"node-a"`), []byte(`"pool_name":"node-b"`), 1))
	}
	helper := &legacyTestCheckpoint{V1: &legacyTestClaimsV1{PreparedClaims: map[string][]*legacyTestDevice{
		"uid-a": {{RequestNames: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", ContainerEdits: &cdispec.ContainerEdits{Env: []string{"A=1"}}}},
	}}}
	if data, err := helper.marshal(); err == nil {
		f.Add(data)
	}
	f.Add([]byte(`{"checksum":0}`))
	f.Add([]byte(`{"checksum":"x","v1":[]}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		if !isLegacy(data) || slowQuantity.Match(data) {
			return
		}
		s, _ := newTestStore(t)
		if err := os.WriteFile(s.path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		verifyErr := VerifyLegacyChecksums(data)
		if _, err := s.Read(); err != nil {
			after, readErr := os.ReadFile(s.path)
			if readErr != nil || !bytes.Equal(after, data) {
				t.Fatalf("a rejected legacy checkpoint was modified: %v", err)
			}
			return
		}
		if verifyErr != nil {
			t.Fatalf("legacy checkpoint with a bad checksum was accepted: %v", verifyErr)
		}
		migrated, err := os.ReadFile(s.path)
		if err != nil {
			t.Fatal(err)
		}
		again, err := s.Read()
		if err != nil {
			t.Fatalf("read the migrated checkpoint: %v", err)
		}
		// Compare encoded bytes: Quantity.Cmp does not finish for quantities
		// with huge exponents, which a legacy claim status can carry.
		encoded, err := encode(s, again)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(migrated, encoded) {
			t.Fatalf("migrated checkpoint reads back differently:\n%s\n%s", migrated, encoded)
		}
	})
}

// FuzzRoundTrip writes a checkpoint built from fuzzed fields and reads it
// back; a store for another driver must refuse it.
func FuzzRoundTrip(f *testing.F) {
	f.Add("uid-1", "uid-2", testDriver, "gpu-0", "gpu-1", int32(1), "gpu", "A=1", "/dev/gpu0", "nps4")
	f.Add("", "x", "x", "", "", int32(-1), "", "", "", "")

	f.Fuzz(func(t *testing.T, uid1, uid2, driverName, device1, device2 string, slot int32, request, env, devicePath, mode string) {
		// Kubernetes API strings are UTF-8; JSON replaces invalid bytes.
		for _, s := range []string{uid1, uid2, driverName, device1, device2, request, env, devicePath, mode} {
			if !utf8.ValidString(s) {
				return
			}
		}
		if driverName == "" || uid1 == uid2 {
			return
		}
		share := types.UID(uid2)
		cp := &testCheckpoint{
			Core: &apiv2.Checkpoint{
				DriverName: driverName,
				NodeBootID: uid2,
				PreparedClaims: []apiv2.PreparedClaim{
					{
						UID:   types.UID(uid1),
						State: apiv2.PrepareStateCompleted,
						Devices: []apiv2.PreparedDevice{{
							Device:         apiv2.Device{Requests: []string{request}, PoolName: driverName, DeviceName: device1, CDIDeviceIDs: []string{device2}, ShareID: &share},
							ContainerEdits: &apiv2.ContainerEdits{ContainerEdits: cdispec.ContainerEdits{Env: []string{env}, DeviceNodes: []*cdispec.DeviceNode{{Path: devicePath}}}},
						}},
					},
					{UID: types.UID(uid2), Devices: []apiv2.PreparedDevice{{Device: apiv2.Device{DeviceName: device2}}}},
				},
			},
			Node:   &testNode{GPU: &testNodeState{Modes: []string{mode}}},
			Claims: map[types.UID]*testClaim{types.UID(uid1): {GPU: &testClaimState{Groups: []string{env}}}},
			Devices: map[types.UID][]*testDevice{
				types.UID(uid1): {{GPU: &testDeviceState{Slot: &slot, Share: uid2}}},
				types.UID(uid2): {{GPU: &testDeviceState{Share: device1}}},
			},
		}

		s := openStore(t, filepath.Join(t.TempDir(), "checkpoint.json"), driverName, newTestExtension())
		if err := s.Write(cp); err != nil {
			t.Fatalf("write: %v", err)
		}
		got, err := s.Read()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		cp.Core.Extension = &apiv2.ExtensionRef{Name: testExtension, Version: 1}
		if !equality.Semantic.DeepEqual(cp, got) {
			t.Fatalf("round trip changed the checkpoint:\n%#v\n%#v", cp, got)
		}

		other := openStore(t, s.path, driverName+"-other", newTestExtension())
		if _, err := other.Read(); err == nil || !strings.Contains(err.Error(), "driverName") {
			t.Fatalf("a checkpoint of driver %q was not refused by another driver: %v", driverName, err)
		}
	})
}
