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

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
// Everything in this file reads that format and goes when support ends.
//
// The checksum follows k8s.io/kubernetes pkg/kubelet/checkpointmanager/checksum
// (Copyright The Kubernetes Authors, Apache-2.0).

package checkpoint

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/dump"
	"k8s.io/klog/v2"
	cdispec "tags.cncf.io/container-device-interface/specs-go"

	apiv2 "github.com/Project-HAMi/dra-lib/api/checkpoint/v2"
)

// legacyListDevice is a device of the vendor-neutral checkpointmanager
// layout: claims as lists of kubelet plugin devices with their CDI edits.
type legacyListDevice struct {
	RequestNames   []string                `json:"request_names"`
	PoolName       string                  `json:"pool_name"`
	DeviceName     string                  `json:"device_name"`
	CDIDeviceIDs   []string                `json:"cdi_device_ids"`
	ContainerEdits *cdispec.ContainerEdits `json:"ContainerEdits"`
}

func isLegacy(data []byte) bool {
	var probe struct {
		APIVersion string           `json:"apiVersion"`
		Checksum   *json.RawMessage `json:"checksum"`
	}
	return json.Unmarshal(data, &probe) == nil && probe.APIVersion == "" && probe.Checksum != nil
}

// migrateLegacy converts a legacy checkpoint and writes it in the current
// format. The extension's own legacy readers go first; the built-in reader
// knows only the vendor-neutral layout. A legacy file with a bad checksum is
// an error and is not modified.
func (s *Store[N, C, D]) migrateLegacy(data []byte) (*Checkpoint[N, C, D], error) {
	cp, err := s.readExtensionLegacy(data)
	if err != nil {
		return nil, fmt.Errorf("read legacy checkpoint %s: %w", s.path, err)
	}
	if cp == nil {
		core, err := readLegacy(data)
		if err != nil {
			return nil, fmt.Errorf("read legacy checkpoint %s: %w", s.path, err)
		}
		if cp, err = s.typed(core); err != nil {
			return nil, fmt.Errorf("read legacy checkpoint %s: %w", s.path, err)
		}
	}
	if cp.Core == nil {
		cp.Core = &apiv2.Checkpoint{}
	}
	cp.Core.DriverName = s.driverName
	klog.Warningf("Checkpoint %s is in the legacy kubelet checkpointmanager format, which is deprecated and will be removed in a future version; migrating it to %s/%s.", s.path, s.group, apiv2.Version)
	if err := s.Write(cp); err != nil {
		return nil, err
	}
	return cp, nil
}

// readExtensionLegacy tries the extension's legacy readers in order. It
// returns nil if none recognises the data.
func (s *Store[N, C, D]) readExtensionLegacy(data []byte) (*Checkpoint[N, C, D], error) {
	if s.ext == nil {
		return nil, nil
	}
	for _, read := range s.ext.Legacy {
		cp, err := read(data)
		if errors.Is(err, ErrNotThisLayout) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if cp.Claims == nil {
			cp.Claims = map[types.UID]*C{}
		}
		if cp.Devices == nil {
			cp.Devices = map[types.UID][]*D{}
		}
		return cp, nil
	}
	return nil, nil
}

// readLegacy reads the vendor-neutral layout. Any other member is driver
// state only the driver knows; it is an error naming the member, and the file
// is left for the driver's own legacy reader.
func readLegacy(data []byte) (*apiv2.Checkpoint, error) {
	if err := VerifyLegacyChecksums(data); err != nil {
		return nil, err
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if err := onlyNeutral(file, "", "checksum", "v1"); err != nil {
		return nil, err
	}
	checkpoint := &apiv2.Checkpoint{}
	var v1 map[string]json.RawMessage
	if raw := file["v1"]; raw != nil {
		if err := json.Unmarshal(raw, &v1); err != nil {
			return nil, fmt.Errorf("v1: %w", err)
		}
	}
	if err := onlyNeutral(v1, "v1.", "preparedClaims"); err != nil {
		return nil, err
	}
	var claims map[string]json.RawMessage
	if raw := v1["preparedClaims"]; raw != nil {
		if err := json.Unmarshal(raw, &claims); err != nil {
			return nil, fmt.Errorf("v1.preparedClaims: %w", err)
		}
	}
	for _, uid := range slices.Sorted(maps.Keys(claims)) {
		var devices []json.RawMessage
		if err := json.Unmarshal(claims[uid], &devices); err != nil {
			return nil, fmt.Errorf("legacy claim %s is not a device list, so its layout is driver-specific (%w); %s", uid, err, driverReaderHint)
		}
		claim := apiv2.PreparedClaim{UID: types.UID(uid)}
		for j, raw := range devices {
			at := fmt.Sprintf("v1.preparedClaims[%q][%d]", uid, j)
			var members map[string]json.RawMessage
			if err := json.Unmarshal(raw, &members); err != nil {
				return nil, fmt.Errorf("%s: %w", at, err)
			}
			if err := onlyNeutral(members, at+".", "request_names", "pool_name", "device_name", "cdi_device_ids", "ContainerEdits"); err != nil {
				return nil, err
			}
			var d legacyListDevice
			if err := json.Unmarshal(raw, &d); err != nil {
				return nil, fmt.Errorf("%s: %w", at, err)
			}
			device := apiv2.PreparedDevice{
				Device: apiv2.Device{Requests: d.RequestNames, PoolName: d.PoolName, DeviceName: d.DeviceName, CDIDeviceIDs: d.CDIDeviceIDs},
			}
			if d.ContainerEdits != nil {
				device.ContainerEdits = &apiv2.ContainerEdits{ContainerEdits: *d.ContainerEdits}
			}
			claim.Devices = append(claim.Devices, device)
		}
		checkpoint.PreparedClaims = append(checkpoint.PreparedClaims, claim)
	}
	return checkpoint, nil
}

const driverReaderHint = "read this file with the driver's own legacy reader (Extension.Legacy, in the driver repository)"

// onlyNeutral returns an error naming the first non-null member of obj that
// is not one of known.
func onlyNeutral(obj map[string]json.RawMessage, at string, known ...string) error {
	for _, name := range slices.Sorted(maps.Keys(obj)) {
		if !slices.Contains(known, name) && string(obj[name]) != "null" {
			return fmt.Errorf("legacy checkpoint member %s%s is driver state dra-lib does not read; %s", at, name, driverReaderHint)
		}
	}
	return nil
}

// VerifyLegacyChecksums checks the checksums the kubelet checkpointmanager
// stored in a legacy checkpoint. Each covers the compact JSON of its object
// with the checksum set to 0; the top-level one excludes the separately
// checksummed v2 section. Extension.Legacy readers call it before trusting
// the data.
func VerifyLegacyChecksums(data []byte) error {
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return err
	}
	top, err := legacyMembers(compact.Bytes())
	if err != nil {
		return err
	}
	var v2 json.RawMessage
	outer := top[:0:0]
	for _, m := range top {
		if m.key == "v2" {
			v2 = m.value
			continue
		}
		outer = append(outer, m)
	}
	if err := verifyLegacyChecksum(outer); err != nil {
		return err
	}
	if v2 == nil {
		return nil
	}
	members, err := legacyMembers(v2)
	if err != nil {
		return err
	}
	if err := verifyLegacyChecksum(members); err != nil {
		return fmt.Errorf("v2: %w", err)
	}
	return nil
}

type legacyMember struct {
	key   string
	value json.RawMessage
}

// legacyMembers returns the members of a JSON object in file order.
func legacyMembers(object []byte) ([]legacyMember, error) {
	dec := json.NewDecoder(bytes.NewReader(object))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("checkpoint is not a JSON object")
	}
	var members []legacyMember
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		members = append(members, legacyMember{key: tok.(string), value: value})
	}
	return members, nil
}

func verifyLegacyChecksum(members []legacyMember) error {
	var buf bytes.Buffer
	var expected *uint64
	buf.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, _ := json.Marshal(m.key)
		buf.Write(key)
		buf.WriteByte(':')
		if m.key != "checksum" {
			buf.Write(m.value)
			continue
		}
		sum, err := strconv.ParseUint(string(m.value), 10, 64)
		if err != nil {
			return fmt.Errorf("checksum: %w", err)
		}
		expected = &sum
		buf.WriteByte('0')
	}
	buf.WriteByte('}')
	if expected == nil {
		return errors.New("checkpoint has no checksum")
	}
	// FNV-32a over the spew dump, as checkpointmanager/checksum.New does.
	hash := fnv.New32a()
	_, _ = fmt.Fprintf(hash, "%v", dump.ForHash(buf.Bytes())) // hash.Hash.Write never fails
	if actual := uint64(hash.Sum32()); actual != *expected {
		return fmt.Errorf("checkpoint is corrupted: checksum %d, expected %d", actual, *expected)
	}
	return nil
}
