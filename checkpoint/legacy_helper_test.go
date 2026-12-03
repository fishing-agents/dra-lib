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
	"fmt"
	"hash/fnv"

	"k8s.io/apimachinery/pkg/util/dump"
	cdispec "tags.cncf.io/container-device-interface/specs-go"
)

// legacyTestCheckpoint writes and reads the kubelet checkpointmanager format the
// way the drivers used it: the driver's v1 payload wrapped with a checksum,
// which is FNV-32a over the spew dump of the JSON marshalled with checksum 0.
// It is written independently of legacy.go so tests can check that reader.
type legacyTestCheckpoint struct {
	Checksum uint64              `json:"checksum"`
	V1       *legacyTestClaimsV1 `json:"v1,omitempty"`
}

// legacyTestClaimsV1 is the vendor-neutral payload: claims as device lists.
type legacyTestClaimsV1 struct {
	PreparedClaims map[string][]*legacyTestDevice `json:"preparedClaims,omitempty"`
}

type legacyTestDevice struct {
	RequestNames   []string                `json:"request_names,omitempty"`
	PoolName       string                  `json:"pool_name,omitempty"`
	DeviceName     string                  `json:"device_name,omitempty"`
	CDIDeviceIDs   []string                `json:"cdi_device_ids,omitempty"`
	ContainerEdits *cdispec.ContainerEdits `json:"ContainerEdits"`
}

func legacyTestChecksum(data []byte) uint64 {
	hash := fnv.New32a()
	_, _ = fmt.Fprintf(hash, "%v", dump.ForHash(data))
	return uint64(hash.Sum32())
}

// marshal returns the checkpoint with its checksum set, as checkpointmanager
// CreateCheckpoint does: marshal with checksum 0, hash, marshal again.
func (cp *legacyTestCheckpoint) marshal() ([]byte, error) {
	cp.Checksum = 0
	out, err := json.Marshal(cp)
	if err != nil {
		return nil, err
	}
	cp.Checksum = legacyTestChecksum(out)
	return json.Marshal(cp)
}

// unmarshal reads data and verifies its checksum, as checkpointmanager
// GetCheckpoint does.
func (cp *legacyTestCheckpoint) unmarshal(data []byte) error {
	if err := json.Unmarshal(data, cp); err != nil {
		return err
	}
	sum := cp.Checksum
	cp.Checksum = 0
	out, err := json.Marshal(cp)
	cp.Checksum = sum
	if err != nil {
		return err
	}
	if legacyTestChecksum(out) != sum {
		return fmt.Errorf("checksum mismatch")
	}
	return nil
}
