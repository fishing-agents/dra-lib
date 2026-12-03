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

	"k8s.io/apimachinery/pkg/types"
)

// None is the payload type of a level an extension does not use, and of
// every level of a store without an extension.
type None struct{}

// Codec turns the payload of one level into the driver's type and back.
type Codec[T any] interface {
	Encode(*T) (json.RawMessage, error)
	Decode(json.RawMessage) (*T, error)
}

// JSONCodec encodes a payload with encoding/json. Like the core decoder it
// ignores unknown fields.
type JSONCodec[T any] struct{}

func (JSONCodec[T]) Encode(v *T) (json.RawMessage, error) { return json.Marshal(v) }

func (JSONCodec[T]) Decode(data json.RawMessage) (*T, error) {
	v := new(T)
	if err := json.Unmarshal(data, v); err != nil {
		return nil, err
	}
	return v, nil
}

// Extension is the driver-owned part of a checkpoint: N is its node, C its
// claim and D its device state. The store keeps the payloads next to the core
// and records Name and Version in the file.
type Extension[N, C, D any] struct {
	// Name identifies the extension, usually the DRA driver name.
	Name string
	// Version is the payload schema version this build writes. A file with a
	// newer version is refused.
	Version int
	// Codecs of the levels the extension uses. A payload at a level without
	// a codec is an error.
	Node   Codec[N]
	Claim  Codec[C]
	Device Codec[D]
	// Migrations[k] rewrites payloads of version k to version k+1. Version 1
	// is the shape a v1 checkpoint converts to (see v2.ConvertFromV1). Forward
	// only, never removed.
	Migrations map[int]func(*RawPayloads) error
	// Legacy reads this driver's checkpointmanager layouts, before the store's
	// built-in reader. A reader returns ErrNotThisLayout for data it does not
	// recognise.
	Legacy []func(data []byte) (*Checkpoint[N, C, D], error)
	// Validate, if set, runs after a checkpoint is decoded and before it is
	// written.
	Validate func(*Checkpoint[N, C, D]) error
}

// ErrNotThisLayout is returned by an Extension.Legacy reader for data in
// another layout.
var ErrNotThisLayout = errors.New("not this legacy checkpoint layout")

// RawPayloads are the payloads of one checkpoint as stored, for migrations.
// Claims and Devices are keyed by claim UID. A Devices entry is index-aligned
// with the claim's core devices, nil where a device has no payload; it must
// keep its length.
type RawPayloads struct {
	Node    json.RawMessage
	Claims  map[types.UID]json.RawMessage
	Devices map[types.UID][]json.RawMessage
}
