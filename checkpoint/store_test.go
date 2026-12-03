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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	cdispec "tags.cncf.io/container-device-interface/specs-go"

	apiv2 "github.com/Project-HAMi/dra-lib/api/checkpoint/v2"
)

const (
	testGroup     = "checkpoint.internal.example.com"
	testDriver    = "gpu.example.com"
	testExtension = "gpu.example.com"
)

// The test extension is version 1 of a driver extension: each level's
// payload is the driver's "gpu" member of a v1 checkpoint (see
// apiv2.ConvertFromV1).
type testNode struct {
	GPU *testNodeState `json:"gpu,omitempty"`
}

type testNodeState struct {
	Modes []string `json:"modes,omitempty"`
}

type testClaim struct {
	GPU *testClaimState `json:"gpu,omitempty"`
}

type testClaimState struct {
	Groups []string `json:"groups,omitempty"`
}

type testDevice struct {
	GPU *testDeviceState `json:"gpu,omitempty"`
}

type testDeviceState struct {
	Slot  *int32 `json:"slot,omitempty"`
	Share string `json:"share,omitempty"`
}

type (
	testStore      = Store[testNode, testClaim, testDevice]
	testCheckpoint = Checkpoint[testNode, testClaim, testDevice]
	testExt        = Extension[testNode, testClaim, testDevice]
)

func newTestExtension() *testExt {
	return &testExt{
		Name:    testExtension,
		Version: 1,
		Node:    JSONCodec[testNode]{},
		Claim:   JSONCodec[testClaim]{},
		Device:  JSONCodec[testDevice]{},
	}
}

func openStore(t testing.TB, path, driverName string, ext *testExt) *testStore {
	t.Helper()
	s, err := NewStore(path, Options[testNode, testClaim, testDevice]{Group: testGroup, DriverName: driverName, Extension: ext})
	require.NoError(t, err)
	return s
}

func newTestStore(t testing.TB) (*testStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	return openStore(t, path, testDriver, newTestExtension()), path
}

func seedFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

func v2File(rest string) string {
	return `{"apiVersion":"` + testGroup + `/v2","kind":"Checkpoint","driverName":"` + testDriver + `"` + rest + `}`
}

// assertRefused checks that read fails with msg and leaves the file alone.
func assertRefused(t *testing.T, read func() error, path string, data []byte, msg string) {
	t.Helper()
	assert.ErrorContains(t, read(), msg)
	assert.Equal(t, string(data), string(readFile(t, path)))
}

func readErr[N, C, D any](s *Store[N, C, D]) func() error {
	return func() error { _, err := s.Read(); return err }
}

func emptyCheckpoint() *testCheckpoint {
	return &testCheckpoint{Core: &apiv2.Checkpoint{DriverName: testDriver}, Claims: map[types.UID]*testClaim{}, Devices: map[types.UID][]*testDevice{}}
}

func sampleCheckpoint() *testCheckpoint {
	cp := emptyCheckpoint()
	cp.Core.Extension = &apiv2.ExtensionRef{Name: testExtension, Version: 1}
	cp.Core.NodeBootID = "boot-1"
	cp.Core.PreparedClaims = []apiv2.PreparedClaim{{
		UID:   "uid-1",
		State: apiv2.PrepareStateCompleted,
		Devices: []apiv2.PreparedDevice{{
			Device:         apiv2.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=uid-1-gpu-0"}, ShareID: ptr.To(types.UID("share-1"))},
			ContainerEdits: &apiv2.ContainerEdits{ContainerEdits: cdispec.ContainerEdits{Env: []string{"A=1"}}},
		}},
	}}
	cp.Node = &testNode{GPU: &testNodeState{Modes: []string{"nps4"}}}
	cp.Devices["uid-1"] = []*testDevice{{GPU: &testDeviceState{Slot: ptr.To[int32](50)}}}
	return cp
}

func TestReadMissingFile(t *testing.T) {
	s, path := newTestStore(t)
	cp, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, emptyCheckpoint(), cp)
	assert.NoFileExists(t, path)
}

func TestWriteReadRoundTrip(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))
	data := string(readFile(t, path))
	assert.Contains(t, data, `"apiVersion":"`+testGroup+`/v2"`)
	assert.Contains(t, data, `"kind":"Checkpoint"`)
	assert.Contains(t, data, `"extension":{"name":"`+testExtension+`","version":1}`)
	assert.Contains(t, data, `"driver":{"gpu":{"slot":50}}`)
	assert.NotContains(t, strings.TrimSuffix(data, "\n"), "\n", "checkpoint must be written on a single line")
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, sampleCheckpoint(), got)

	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "temp files must not be left behind")
}

func TestWriteKeepsTypedStateAsTheSource(t *testing.T) {
	s, _ := newTestStore(t)
	cp := sampleCheckpoint()
	require.NoError(t, s.Write(cp))
	assert.Nil(t, cp.Core.PreparedClaims[0].Devices[0].Driver, "payloads live in the typed fields between writes")
	cp.Devices["uid-1"][0].GPU.Slot = ptr.To[int32](25)
	require.NoError(t, s.Write(cp))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, int32(25), *got.Devices["uid-1"][0].GPU.Slot)
}

func TestWriteDropsStateOfRemovedClaims(t *testing.T) {
	s, _ := newTestStore(t)
	cp := sampleCheckpoint()
	cp.Claims["gone"] = &testClaim{GPU: &testClaimState{}}
	cp.Devices["gone"] = []*testDevice{{GPU: &testDeviceState{Share: "k"}}}
	require.NoError(t, s.Write(cp))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, sampleCheckpoint(), got)
}

func TestWriteRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*testCheckpoint)
		err    string
	}{
		"too many device payloads": {func(cp *testCheckpoint) { cp.Devices["uid-1"] = append(cp.Devices["uid-1"], &testDevice{}) }, "2 device payloads for 1 devices"},
		"other driver":             {func(cp *testCheckpoint) { cp.Core.DriverName = "other.example.com" }, "other.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			s, path := newTestStore(t)
			cp := sampleCheckpoint()
			tc.mutate(cp)
			assert.ErrorContains(t, s.Write(cp), tc.err)
			assert.NoFileExists(t, path)
		})
	}
}

func TestWriteSetsDriverName(t *testing.T) {
	s, _ := newTestStore(t)
	cp := sampleCheckpoint()
	cp.Core.DriverName = ""
	require.NoError(t, s.Write(cp))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, testDriver, got.Core.DriverName)
}

func TestNewStoreValidatesOptions(t *testing.T) {
	type opts = Options[testNode, testClaim, testDevice]
	for name, o := range map[string]opts{
		"no group":            {DriverName: testDriver},
		"no driver":           {Group: testGroup},
		"extension no name":   {Group: testGroup, DriverName: testDriver, Extension: &testExt{Version: 1}},
		"extension version 0": {Group: testGroup, DriverName: testDriver, Extension: &testExt{Name: testExtension}},
		"missing migration 1": {Group: testGroup, DriverName: testDriver, Extension: &testExt{Name: testExtension, Version: 2}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewStore("checkpoint.json", o)
			assert.Error(t, err)
		})
	}
}

// Every refusal leaves the file alone: a newer driver wrote it, or another
// driver, and nothing here may drop its state.
func TestReadRefusesUnknownSchemaLoudly(t *testing.T) {
	coreOnly := func(t *testing.T, path string) func() error {
		s, err := NewStore(path, Options[None, None, None]{Group: testGroup, DriverName: testDriver})
		require.NoError(t, err)
		return readErr(s)
	}
	withExt := func(t *testing.T, path string) func() error {
		return readErr(openStore(t, path, testDriver, newTestExtension()))
	}
	otherDriver := func(t *testing.T, path string) func() error {
		return readErr(openStore(t, path, "other.example.com", newTestExtension()))
	}
	noNodeCodec := func(t *testing.T, path string) func() error {
		ext := newTestExtension()
		ext.Node = nil
		return readErr(openStore(t, path, testDriver, ext))
	}
	for name, tc := range map[string]struct {
		data  string
		store func(*testing.T, string) func() error
		err   string
	}{
		"newer core version": {
			`{"apiVersion":"` + testGroup + `/v3","kind":"Checkpoint","driverName":"` + testDriver + `"}`, withExt, "v3",
		},
		"other group": {
			`{"apiVersion":"checkpoint.internal.other.com/v2","kind":"Checkpoint","driverName":"` + testDriver + `"}`, withExt, "checkpoint.internal.other.com",
		},
		"corrupt":             {`{"apiVersion":"` + testGroup + `/v2","kind":"Checkpoint","preparedClaims":`, withExt, "decode checkpoint"},
		"missing driver name": {`{"apiVersion":"` + testGroup + `/v2","kind":"Checkpoint"}`, withExt, "driverName"},
		"other driver":        {v2File(""), otherDriver, testDriver},
		"newer extension version": {
			v2File(`,"extension":{"name":"` + testExtension + `","version":2}`), withExt, "newer than version 1",
		},
		"other extension": {
			v2File(`,"extension":{"name":"other.example.com","version":1}`), withExt, "other.example.com",
		},
		"payload without extension reference": {
			v2File(`,"driver":{"x":1}`), withExt, "without an extension reference",
		},
		"extension in a core-only store": {
			v2File(`,"extension":{"name":"` + testExtension + `","version":1}`), coreOnly, "the store has no extension",
		},
		"payload in a core-only store": {
			v2File(`,"preparedClaims":[{"uid":"a","devices":[{"device":{"poolName":"p","deviceName":"d"},"driver":{"x":1}}]}]`), coreOnly, "the store has no extension",
		},
		"v1 driver state in a core-only store": {
			`{"apiVersion":"` + testGroup + `/v1","kind":"Checkpoint","driverName":"` + testDriver + `","gpu":{"modes":["nps4"]}}`, coreOnly, "the store has no extension",
		},
		"payload at a level without a codec": {
			v2File(`,"extension":{"name":"` + testExtension + `","version":1},"driver":{"x":1}`), noNodeCodec, "no codec",
		},
		"duplicate claim in a core-only store": {
			`{"driverName":"` + testDriver + `","preparedClaims":[{},{}]}`, coreOnly, `duplicate claim ""`,
		},
		"duplicate claim": {
			v2File(`,"extension":{"name":"` + testExtension + `","version":1},"preparedClaims":[{"uid":"a"},{"uid":"a"}]`), withExt, `duplicate claim "a"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := seedFile(t, []byte(tc.data))
			assertRefused(t, tc.store(t, path), path, []byte(tc.data), tc.err)
		})
	}
}

func TestCoreOnlyStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	s, err := NewStore(path, Options[None, None, None]{Group: testGroup, DriverName: testDriver})
	require.NoError(t, err)
	cp := &Checkpoint[None, None, None]{Core: &apiv2.Checkpoint{PreparedClaims: []apiv2.PreparedClaim{{UID: "uid-1"}}}}
	require.NoError(t, s.Write(cp))
	assert.NotContains(t, string(readFile(t, path)), `"extension"`)
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, []apiv2.PreparedClaim{{UID: "uid-1"}}, got.Core.PreparedClaims)

	cp.Devices = map[types.UID][]*None{"uid-1": {{}}}
	assert.ErrorContains(t, s.Write(cp), "the store has no extension")
}

// testDeviceV2 is version 2 of the test extension: the share moved out of
// the "gpu" member.
type testDeviceV2 struct {
	Slot     *int32 `json:"slot,omitempty"`
	ShareKey string `json:"shareKey,omitempty"`
}

func TestReadMigratesExtensionForward(t *testing.T) {
	path := seedFile(t, []byte(`{"apiVersion":"`+testGroup+`/v1","kind":"Checkpoint","driverName":"`+testDriver+`","preparedClaims":[{"uid":"a","devices":[`+
		`{"device":{"poolName":"p","deviceName":"d0"},"gpu":{"share":"k0"}},{"device":{"poolName":"p","deviceName":"d1"}}]}]}`))
	ext := &Extension[None, None, testDeviceV2]{
		Name: testExtension, Version: 2, Device: JSONCodec[testDeviceV2]{},
		Migrations: map[int]func(*RawPayloads) error{1: func(raw *RawPayloads) error {
			for uid, devices := range raw.Devices {
				for j, d := range devices {
					if d == nil {
						continue
					}
					var old testDevice
					if err := json.Unmarshal(d, &old); err != nil {
						return err
					}
					var next testDeviceV2
					if old.GPU != nil {
						next = testDeviceV2{Slot: old.GPU.Slot, ShareKey: old.GPU.Share}
					}
					data, err := json.Marshal(next)
					if err != nil {
						return err
					}
					raw.Devices[uid][j] = data
				}
			}
			return nil
		}},
	}
	s, err := NewStore(path, Options[None, None, testDeviceV2]{Group: testGroup, DriverName: testDriver, Extension: ext})
	require.NoError(t, err)
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, &apiv2.ExtensionRef{Name: testExtension, Version: 2}, got.Core.Extension)
	assert.Equal(t, map[types.UID][]*testDeviceV2{"a": {{ShareKey: "k0"}, nil}}, got.Devices)

	require.NoError(t, s.Write(got))
	data := string(readFile(t, path))
	assert.Contains(t, data, `"apiVersion":"`+testGroup+`/v2"`)
	assert.Contains(t, data, `"extension":{"name":"`+testExtension+`","version":2}`)
	assert.Contains(t, data, `"driver":{"shareKey":"k0"}`)
}

func TestReadUsesExtensionLegacyReaders(t *testing.T) {
	legacy := readFile(t, "testdata/legacy-device-list.json")
	var calls []string
	ext := newTestExtension()
	ext.Legacy = []func([]byte) (*testCheckpoint, error){
		func([]byte) (*testCheckpoint, error) { calls = append(calls, "other"); return nil, ErrNotThisLayout },
		func([]byte) (*testCheckpoint, error) {
			calls = append(calls, "mine")
			return &testCheckpoint{Core: &apiv2.Checkpoint{NodeBootID: "from-extension"}}, nil
		},
	}
	got, err := openStore(t, seedFile(t, legacy), testDriver, ext).Read()
	require.NoError(t, err)
	assert.Equal(t, []string{"other", "mine"}, calls)
	assert.Equal(t, "from-extension", got.Core.NodeBootID)
	assert.Equal(t, testDriver, got.Core.DriverName)

	ext.Legacy = ext.Legacy[:1]
	got, err = openStore(t, seedFile(t, legacy), testDriver, ext).Read()
	require.NoError(t, err)
	assert.Equal(t, deviceListLegacyWant(), got, "the built-in reader is the fallback")
}

// deviceListLegacyWant is testdata/legacy-device-list.json once the test store has
// migrated it.
func deviceListLegacyWant() *testCheckpoint {
	cp := emptyCheckpoint()
	cp.Core.Extension = &apiv2.ExtensionRef{Name: testExtension, Version: 1}
	cp.Core.PreparedClaims = []apiv2.PreparedClaim{
		{UID: "claim-uid-1", Devices: []apiv2.PreparedDevice{
			{
				Device: apiv2.Device{Requests: []string{"npu"}, PoolName: "node-a", DeviceName: "npu-0", CDIDeviceIDs: []string{"ascend.project-hami.io/npu=claim-uid-1-npu-0"}},
				ContainerEdits: &apiv2.ContainerEdits{ContainerEdits: cdispec.ContainerEdits{
					Env:         []string{"ASCEND_VISIBLE_DEVICES=0"},
					DeviceNodes: []*cdispec.DeviceNode{{Path: "/dev/davinci0"}},
				}},
			},
			{Device: apiv2.Device{Requests: []string{"vnpu"}, PoolName: "node-a", DeviceName: "npu-1-vir02", CDIDeviceIDs: []string{"ascend.project-hami.io/npu=claim-uid-1-npu-1-vir02"}}},
		}},
		{UID: "claim-uid-2", Devices: []apiv2.PreparedDevice{{Device: apiv2.Device{PoolName: "node-a", DeviceName: "npu-2"}}}},
	}
	return cp
}

func TestReadMigratesLegacy(t *testing.T) {
	path := seedFile(t, readFile(t, "testdata/legacy-device-list.json"))
	s := openStore(t, path, testDriver, newTestExtension())
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, deviceListLegacyWant(), got)
	migrated := readFile(t, path)
	assert.Contains(t, string(migrated), `"apiVersion":"`+testGroup+`/v2"`)
	assert.NotContains(t, string(migrated), `"checksum"`)

	// Second run reads the new format and leaves the file alone.
	got, err = s.Read()
	require.NoError(t, err)
	assert.Equal(t, deviceListLegacyWant(), got)
	assert.Equal(t, migrated, readFile(t, path))
}

// checksummed fills in the checkpointmanager checksum of a legacy object
// written with "checksum":0 and without a v2 member.
func checksummed(object string) string {
	return strings.Replace(object, `"checksum":0`, fmt.Sprintf(`"checksum":%d`, legacyTestChecksum([]byte(object))), 1)
}

// Driver layouts are refused with the member named, and left for the
// driver's own legacy reader.
func TestReadLegacyRefusesDriverState(t *testing.T) {
	device := `{"pool_name":"node-a","device_name":"gpu-0","ContainerEdits":null`
	v2 := checksummed(`{"checksum":0,"preparedClaims":{}}`)
	for name, tc := range map[string]struct{ data, err string }{
		"node member":   {checksummed(`{"checksum":0,"v1":{"preparedClaims":{},"activeMemoryMode":"nps4"}}`), "v1.activeMemoryMode"},
		"device member": {checksummed(`{"checksum":0,"v1":{"preparedClaims":{"uid-a":[` + device + `,"partitionSlot":1}]}}}`), `v1.preparedClaims["uid-a"][0].partitionSlot`},
		"claim object":  {checksummed(`{"checksum":0,"v1":{"preparedClaims":{"uid-a":{"preparedDevices":[]}}}}`), "legacy claim uid-a is not a device list"},
		"v2 section":    {strings.TrimSuffix(checksummed(`{"checksum":0}`), "}") + `,"v2":` + v2 + `}`, "member v2 is driver state"},
	} {
		t.Run(name, func(t *testing.T) {
			path := seedFile(t, []byte(tc.data))
			assertRefused(t, readErr(openStore(t, path, testDriver, newTestExtension())), path, []byte(tc.data), tc.err)
			assert.ErrorContains(t, readErr(openStore(t, path, testDriver, newTestExtension()))(), "the driver's own legacy reader")
		})
	}

	null := checksummed(`{"checksum":0,"v1":{"preparedClaims":{"uid-a":[` + device + `,"partitionSlot":null}]}}}`)
	_, err := openStore(t, seedFile(t, []byte(null)), testDriver, newTestExtension()).Read()
	assert.NoError(t, err, "a null member holds no state")
}

func TestReadLegacyBadChecksum(t *testing.T) {
	helper, _ := helperLegacyCheckpoint(t)
	var cp legacyTestCheckpoint
	require.NoError(t, cp.unmarshal(helper))
	for name, tc := range map[string]struct {
		data     []byte
		old, new string
	}{
		"legacy-device-list.json": {readFile(t, "testdata/legacy-device-list.json"), `"device_name":"npu-2"`, `"device_name":"npu-3"`},
		"helper checksum":         {helper, fmt.Sprintf(`"checksum":%d`, cp.Checksum), fmt.Sprintf(`"checksum":%d`, cp.Checksum+1)},
	} {
		t.Run(name, func(t *testing.T) {
			tampered := []byte(strings.Replace(string(tc.data), tc.old, tc.new, 1))
			require.NotEqual(t, tc.data, tampered)
			path := seedFile(t, tampered)
			assertRefused(t, readErr(openStore(t, path, testDriver, newTestExtension())), path, tampered, "checksum")
		})
	}
}

func TestUpdateAppliesAllChangesInOneWrite(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))

	require.NoError(t, s.Update(func(cp *testCheckpoint) error {
		cp.Core.PreparedClaims = append(cp.Core.PreparedClaims, apiv2.PreparedClaim{UID: "uid-2"}, apiv2.PreparedClaim{UID: "uid-3"})
		cp.Core.PreparedClaims = cp.Core.PreparedClaims[1:]
		cp.Claims["uid-3"] = &testClaim{GPU: &testClaimState{}}
		return nil
	}))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, []apiv2.PreparedClaim{{UID: "uid-2"}, {UID: "uid-3"}}, got.Core.PreparedClaims)
	assert.Equal(t, map[types.UID]*testClaim{"uid-3": {GPU: &testClaimState{}}}, got.Claims)
	assert.Empty(t, got.Devices, "the removed claim's device state is gone with it")

	before := readFile(t, path)
	assert.ErrorContains(t, s.Update(func(cp *testCheckpoint) error {
		cp.Core.PreparedClaims = nil
		return errors.New("prepare failed")
	}), "prepare failed")
	assert.Equal(t, before, readFile(t, path), "a failed update must not write")
}

func TestReadSeesChangesFromOtherWriters(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))
	_, err := s.Read()
	require.NoError(t, err)

	other := openStore(t, path, testDriver, newTestExtension())
	require.NoError(t, other.Write(&testCheckpoint{Core: &apiv2.Checkpoint{NodeBootID: "boot-2"}}))

	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, "boot-2", got.Core.NodeBootID)
	require.NoError(t, s.Update(func(cp *testCheckpoint) error {
		assert.Equal(t, "boot-2", cp.Core.NodeBootID)
		return nil
	}))
}

func TestWriteSyncsDirectoryAfterRename(t *testing.T) {
	s, path := newTestStore(t)
	var synced []string
	orig := syncDir
	t.Cleanup(func() { syncDir = orig })
	syncDir = func(dir string) error {
		data, err := os.ReadFile(path)
		require.NoError(t, err, "the directory is synced after the rename")
		assert.Contains(t, string(data), `"driverName":"`+testDriver+`"`)
		synced = append(synced, dir)
		return orig(dir)
	}
	require.NoError(t, s.Write(sampleCheckpoint()))
	assert.Equal(t, []string{filepath.Dir(path)}, synced)

	syncDir = func(string) error { return errors.New("injected sync failure") }
	assert.ErrorContains(t, s.Write(sampleCheckpoint()), "injected sync failure")
}

// v1CheckpointWant is testdata/v1-checkpoint.json: a v1 file whose "gpu"
// members are driver state dra-lib does not know, as the vendor sections of
// v0.1.0 files are now.
func v1CheckpointWant() *testCheckpoint {
	cp := emptyCheckpoint()
	cp.Core.Extension = &apiv2.ExtensionRef{Name: testExtension, Version: 1}
	cp.Core.NodeBootID = "boot-id-1"
	cp.Core.PreparedClaims = []apiv2.PreparedClaim{
		{
			UID: "claim-uid-1", Name: "claim-1", Namespace: "default", State: apiv2.PrepareStateCompleted,
			Status: &resourcev1.ResourceClaimStatus{Allocation: &resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{
				Results: []resourcev1.DeviceRequestAllocationResult{{Request: "gpu", Driver: testDriver, Pool: "node-a", Device: "gpu-0"}},
			}}},
			Devices: []apiv2.PreparedDevice{
				{
					Device:         apiv2.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=claim-uid-1-gpu-0"}},
					ContainerEdits: &apiv2.ContainerEdits{ContainerEdits: cdispec.ContainerEdits{Env: []string{"GPU=0"}, DeviceNodes: []*cdispec.DeviceNode{{Path: "/dev/gpu0"}}}},
				},
				{Device: apiv2.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-1"}},
			},
		},
		{UID: "claim-uid-2", Name: "claim-2", Namespace: "team-a", State: apiv2.PrepareStateStarted},
	}
	cp.Node = &testNode{GPU: &testNodeState{Modes: []string{"nps4"}}}
	cp.Claims["claim-uid-1"] = &testClaim{GPU: &testClaimState{Groups: []string{"mps-claim-uid-1"}}}
	cp.Devices["claim-uid-1"] = []*testDevice{{GPU: &testDeviceState{Slot: ptr.To[int32](1), Share: "claim-uid-1/gpu/gpu-0/"}}, nil}
	return cp
}

// The v1 reader is pinned: testdata/v1-checkpoint.json decodes as v1, converts
// to v2 with its driver members as payloads of extension version 1, and is
// written as testdata/v2-from-v1-checkpoint.json.
func TestReadV1File(t *testing.T) {
	data := readFile(t, "testdata/v1-checkpoint.json")
	path := seedFile(t, data)
	s := openStore(t, path, testDriver, newTestExtension())
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, v1CheckpointWant(), got)
	assert.Equal(t, data, readFile(t, path), "reading a v1 file does not write")

	require.NoError(t, s.Write(got))
	assert.Equal(t, string(readFile(t, "testdata/v2-from-v1-checkpoint.json")), string(readFile(t, path)))

	again, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, v1CheckpointWant(), again)
}

// helperLegacyCheckpoint is a device-list legacy checkpoint written with the
// test helper, and what it migrates to.
func helperLegacyCheckpoint(t *testing.T) ([]byte, *testCheckpoint) {
	t.Helper()
	edits := cdispec.ContainerEdits{Env: []string{"A=1"}, DeviceNodes: []*cdispec.DeviceNode{{Path: "/dev/kfd"}}}
	legacy := &legacyTestCheckpoint{V1: &legacyTestClaimsV1{PreparedClaims: map[string][]*legacyTestDevice{
		"uid-b": {{PoolName: "node-a", DeviceName: "gpu-1"}},
		"uid-a": {{RequestNames: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=uid-a"}, ContainerEdits: &edits}},
	}}}
	data, err := legacy.marshal()
	require.NoError(t, err)
	want := emptyCheckpoint()
	want.Core.Extension = &apiv2.ExtensionRef{Name: testExtension, Version: 1}
	want.Core.PreparedClaims = []apiv2.PreparedClaim{
		{UID: "uid-a", Devices: []apiv2.PreparedDevice{{
			Device:         apiv2.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=uid-a"}},
			ContainerEdits: &apiv2.ContainerEdits{ContainerEdits: edits},
		}}},
		{UID: "uid-b", Devices: []apiv2.PreparedDevice{{Device: apiv2.Device{PoolName: "node-a", DeviceName: "gpu-1"}}}},
	}
	return data, want
}

func TestReadMigratesHelperLegacy(t *testing.T) {
	data, want := helperLegacyCheckpoint(t)
	got, err := openStore(t, seedFile(t, data), testDriver, newTestExtension()).Read()
	require.NoError(t, err)
	assert.Equal(t, want, got)
}
