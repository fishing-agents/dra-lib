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

package v2

import (
	"encoding/json"
	"errors"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utiljson "k8s.io/apimachinery/pkg/util/json"
)

// v1 members that are core fields in v2. Every other member is driver state.
var (
	v1CheckpointCore = members("apiVersion", "kind", "driverName", "nodeBootID", "preparedClaims")
	v1ClaimCore      = members("uid", "name", "namespace", "state", "abortedAt", "status", "devices")
	v1DeviceCore     = members("device", "containerEdits")
)

func members(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

type object = map[string]json.RawMessage

// ConvertFromV1 converts the JSON of a v1 checkpoint to v2. The core fields
// carry over unchanged. Every other member of the checkpoint, of a claim or
// of a device is driver state: it moves verbatim into that level's driver
// payload, so version 1 of a driver extension is the v1 shape of the driver's
// own members. The result has no Extension reference; the store sets it.
func ConvertFromV1(data []byte) (*Checkpoint, error) {
	var file object
	if err := utiljson.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if file == nil {
		return nil, errors.New("v1 checkpoint is not a JSON object")
	}
	var claims []json.RawMessage
	if err := unmarshalMember(file, "preparedClaims", &claims); err != nil {
		return nil, err
	}
	out := &Checkpoint{}
	if err := unmarshalCore(file, v1CheckpointCore, "preparedClaims", out); err != nil {
		return nil, err
	}
	out.TypeMeta = metav1.TypeMeta{}
	var err error
	if out.Driver, err = driverState(file, v1CheckpointCore); err != nil {
		return nil, err
	}
	if len(claims) > 0 {
		out.PreparedClaims = make([]PreparedClaim, len(claims))
	}
	for i, raw := range claims {
		claim, err := convertClaimFromV1(raw)
		if err != nil {
			return nil, fmt.Errorf("claim %d: %w", i, err)
		}
		out.PreparedClaims[i] = *claim
	}
	return out, nil
}

func convertClaimFromV1(data []byte) (*PreparedClaim, error) {
	var claim object
	if err := utiljson.Unmarshal(data, &claim); err != nil {
		return nil, err
	}
	var devices []json.RawMessage
	if err := unmarshalMember(claim, "devices", &devices); err != nil {
		return nil, err
	}
	out := &PreparedClaim{}
	if err := unmarshalCore(claim, v1ClaimCore, "devices", out); err != nil {
		return nil, err
	}
	var err error
	if out.Driver, err = driverState(claim, v1ClaimCore); err != nil {
		return nil, err
	}
	if len(devices) > 0 {
		out.Devices = make([]PreparedDevice, len(devices))
	}
	for j, raw := range devices {
		var device object
		if err := utiljson.Unmarshal(raw, &device); err != nil {
			return nil, fmt.Errorf("device %d: %w", j, err)
		}
		d := &out.Devices[j]
		if err := unmarshalCore(device, v1DeviceCore, "", d); err != nil {
			return nil, fmt.Errorf("device %d: %w", j, err)
		}
		if d.Driver, err = driverState(device, v1DeviceCore); err != nil {
			return nil, fmt.Errorf("device %d: %w", j, err)
		}
	}
	return out, nil
}

func unmarshalMember(obj object, name string, into any) error {
	raw, ok := obj[name]
	if !ok {
		return nil
	}
	if err := utiljson.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// unmarshalCore decodes the core members of obj, except skip, into into.
func unmarshalCore(obj object, core map[string]bool, skip string, into any) error {
	coreObj := make(object, len(core))
	for name, raw := range obj {
		if core[name] && name != skip {
			coreObj[name] = raw
		}
	}
	data, err := json.Marshal(coreObj)
	if err != nil {
		return err
	}
	return utiljson.Unmarshal(data, into)
}

// driverState returns the members of obj that are not core, or nil if there
// are none. A null member is no state.
func driverState(obj object, core map[string]bool) (*runtime.RawExtension, error) {
	state := object{}
	for name, raw := range obj {
		if !core[name] && string(raw) != "null" {
			state[name] = raw
		}
	}
	if len(state) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &runtime.RawExtension{Raw: data}, nil
}
