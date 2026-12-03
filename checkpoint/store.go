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

// Package checkpoint reads and writes DRA kubelet plugin checkpoints as
// versioned Kubernetes API objects: the generic core (api/checkpoint/v2) plus
// the typed payloads of one driver extension.
package checkpoint

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	jsonserializer "k8s.io/apimachinery/pkg/runtime/serializer/json"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Project-HAMi/dra-lib/api/checkpoint/install"
	v1 "github.com/Project-HAMi/dra-lib/api/checkpoint/v1"
	api "github.com/Project-HAMi/dra-lib/api/checkpoint/v2"
)

// Options configure a Store.
type Options[N, C, D any] struct {
	// Group is the API group of the checkpoint, e.g.
	// checkpoint.internal.example.com.
	Group string
	// DriverName is the DRA driver that owns the checkpoint. Reading a
	// checkpoint of another driver fails.
	DriverName string
	// Extension holds the driver's own state. Nil for a store that keeps only
	// the core; it then refuses files that carry driver payloads.
	Extension *Extension[N, C, D]
}

// Checkpoint is the core plus the typed driver state. Claims and Devices are
// keyed by claim UID; a Devices entry is index-aligned with the core claim's
// devices. Entries of claims that are not in the core are not written, so
// removing a core claim drops its driver state.
type Checkpoint[N, C, D any] struct {
	Core    *api.Checkpoint
	Node    *N
	Claims  map[types.UID]*C
	Devices map[types.UID][]*D
}

// Store reads and writes the checkpoint file at one path.
type Store[N, C, D any] struct {
	path       string
	driverName string
	group      string
	ext        *Extension[N, C, D]
	v1GVK      schema.GroupVersionKind
	decoder    runtime.Decoder
	encoder    runtime.Encoder
}

func NewStore[N, C, D any](path string, opts Options[N, C, D]) (*Store[N, C, D], error) {
	if opts.Group == "" || opts.DriverName == "" {
		return nil, errors.New("checkpoint store needs a group and a driver name")
	}
	if ext := opts.Extension; ext != nil {
		if ext.Name == "" || ext.Version < 1 {
			return nil, errors.New("checkpoint extension needs a name and a version of at least 1")
		}
		for v := 1; v < ext.Version; v++ {
			if ext.Migrations[v] == nil {
				return nil, fmt.Errorf("checkpoint extension %s has no migration from version %d to %d", ext.Name, v, v+1)
			}
		}
	}
	scheme := install.NewScheme(opts.Group)
	// Checkpoints are only read and written by the driver, so strict decoding
	// would catch little; performance is the better trade-off.
	serializerJSON := jsonserializer.NewSerializerWithOptions(jsonserializer.DefaultMetaFactory, scheme, scheme,
		jsonserializer.SerializerOptions{Pretty: false, Strict: false})
	codecs := serializer.NewCodecFactory(scheme)
	return &Store[N, C, D]{
		path:       path,
		driverName: opts.DriverName,
		group:      opts.Group,
		ext:        opts.Extension,
		// A file without apiVersion is read as v1.
		v1GVK:   schema.GroupVersionKind{Group: opts.Group, Version: v1.Version, Kind: v1.Kind},
		decoder: codecs.UniversalDeserializer(),
		encoder: codecs.EncoderForVersion(serializerJSON, schema.GroupVersion{Group: opts.Group, Version: api.Version}),
	}, nil
}

// Read returns the checkpoint. A missing file is an empty checkpoint. A v1
// checkpoint is converted to v2 and its payloads migrated to the extension's
// version; it is written as v2 by the next Write. A checkpoint in the legacy
// kubelet checkpointmanager format is migrated and written back at once.
//
// The store keeps no cache: every Read and Update reads the file, so the
// caller only needs to hold its own lock around them.
func (s *Store[N, C, D]) Read() (*Checkpoint[N, C, D], error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s.typed(&api.Checkpoint{DriverName: s.driverName})
	}
	if err != nil {
		return nil, err
	}
	if isLegacy(data) {
		return s.migrateLegacy(data)
	}
	return s.parse(data)
}

func (s *Store[N, C, D]) parse(data []byte) (*Checkpoint[N, C, D], error) {
	core, err := s.decode(data)
	if err != nil {
		return nil, fmt.Errorf("decode checkpoint %s: %w", s.path, err)
	}
	if core.DriverName != s.driverName {
		return nil, fmt.Errorf("checkpoint %s has driverName %q, expected %q", s.path, core.DriverName, s.driverName)
	}
	cp, err := s.typed(core)
	if err != nil {
		return nil, fmt.Errorf("checkpoint %s: %w", s.path, err)
	}
	return cp, nil
}

// decode decodes a v1 or v2 checkpoint into v2. Any other version or group is
// an error. The result has no TypeMeta; the store sets it when writing.
func (s *Store[N, C, D]) decode(data []byte) (*api.Checkpoint, error) {
	gvk := s.v1GVK
	obj, _, err := s.decoder.Decode(data, &gvk, nil)
	if err != nil {
		return nil, err
	}
	switch cp := obj.(type) {
	case *api.Checkpoint:
		cp.TypeMeta = metav1.TypeMeta{}
		return cp, nil
	case *v1.Checkpoint:
		return s.fromV1(data)
	default:
		return nil, fmt.Errorf("unexpected checkpoint type %T", obj)
	}
}

// fromV1 converts a v1 checkpoint. Its driver members become payloads of
// version 1 of the store's extension.
func (s *Store[N, C, D]) fromV1(data []byte) (*api.Checkpoint, error) {
	core, err := api.ConvertFromV1(data)
	if err != nil {
		return nil, fmt.Errorf("convert v1 checkpoint: %w", err)
	}
	if s.ext != nil && hasPayloads(core) {
		core.Extension = &api.ExtensionRef{Name: s.ext.Name, Version: 1}
	}
	return core, nil
}

// typed checks the extension of core, migrates its payloads to the store's
// extension version and decodes them. The payload fields of core are cleared:
// the typed fields hold that state until the next Write.
func (s *Store[N, C, D]) typed(core *api.Checkpoint) (*Checkpoint[N, C, D], error) {
	if err := uniqueClaims(core); err != nil {
		return nil, err
	}
	cp := &Checkpoint[N, C, D]{Core: core, Claims: map[types.UID]*C{}, Devices: map[types.UID][]*D{}}
	ref := core.Extension
	if s.ext == nil {
		if ref != nil {
			return nil, fmt.Errorf("has extension %s version %d, but the store has no extension", ref.Name, ref.Version)
		}
		if hasPayloads(core) {
			return nil, errors.New("has driver payloads, but the store has no extension")
		}
		return cp, nil
	}
	if ref == nil {
		if hasPayloads(core) {
			return nil, errors.New("has driver payloads without an extension reference")
		}
		return cp, nil
	}
	if ref.Name != s.ext.Name {
		return nil, fmt.Errorf("has extension %q, expected %q", ref.Name, s.ext.Name)
	}
	if ref.Version > int32(s.ext.Version) {
		return nil, fmt.Errorf("has extension %s version %d, newer than version %d this driver reads", ref.Name, ref.Version, s.ext.Version)
	}
	if ref.Version < 1 {
		return nil, fmt.Errorf("has extension %s with invalid version %d", ref.Name, ref.Version)
	}
	if err := s.migrate(core); err != nil {
		return nil, err
	}
	if err := s.decodePayloads(cp); err != nil {
		return nil, err
	}
	if err := s.validate(cp); err != nil {
		return nil, err
	}
	return cp, nil
}

func (s *Store[N, C, D]) migrate(core *api.Checkpoint) error {
	ref := core.Extension
	if int(ref.Version) == s.ext.Version {
		return nil
	}
	raw := RawPayloads{Node: rawOf(core.Driver), Claims: map[types.UID]json.RawMessage{}, Devices: map[types.UID][]json.RawMessage{}}
	for i := range core.PreparedClaims {
		c := &core.PreparedClaims[i]
		raw.Claims[c.UID] = rawOf(c.Driver)
		devices := make([]json.RawMessage, len(c.Devices))
		for j := range c.Devices {
			devices[j] = rawOf(c.Devices[j].Driver)
		}
		raw.Devices[c.UID] = devices
	}
	for v := int(ref.Version); v < s.ext.Version; v++ {
		if err := s.ext.Migrations[v](&raw); err != nil {
			return fmt.Errorf("migrate extension %s from version %d to %d: %w", s.ext.Name, v, v+1, err)
		}
	}
	core.Driver = rawExtension(raw.Node)
	for i := range core.PreparedClaims {
		c := &core.PreparedClaims[i]
		c.Driver = rawExtension(raw.Claims[c.UID])
		devices := raw.Devices[c.UID]
		if len(devices) != len(c.Devices) {
			return fmt.Errorf("migrate extension %s: claim %s has %d device payloads for %d devices", s.ext.Name, c.UID, len(devices), len(c.Devices))
		}
		for j := range c.Devices {
			c.Devices[j].Driver = rawExtension(devices[j])
		}
	}
	ref.Version = int32(s.ext.Version)
	return nil
}

func (s *Store[N, C, D]) decodePayloads(cp *Checkpoint[N, C, D]) error {
	core := cp.Core
	var err error
	if cp.Node, err = decodePayload(s.ext.Node, core.Driver, "node"); err != nil {
		return err
	}
	for i := range core.PreparedClaims {
		c := &core.PreparedClaims[i]
		claim, err := decodePayload(s.ext.Claim, c.Driver, "claim "+string(c.UID))
		if err != nil {
			return err
		}
		if claim != nil {
			cp.Claims[c.UID] = claim
		}
		var devices []*D
		for j := range c.Devices {
			if c.Devices[j].Driver == nil {
				continue
			}
			if devices == nil {
				devices = make([]*D, len(c.Devices))
			}
			if devices[j], err = decodePayload(s.ext.Device, c.Devices[j].Driver, fmt.Sprintf("claim %s device %d", c.UID, j)); err != nil {
				return err
			}
		}
		if devices != nil {
			cp.Devices[c.UID] = devices
		}
	}
	clearPayloads(core)
	return nil
}

func (s *Store[N, C, D]) validate(cp *Checkpoint[N, C, D]) error {
	if s.ext.Validate == nil {
		return nil
	}
	if err := s.ext.Validate(cp); err != nil {
		return fmt.Errorf("validate extension %s: %w", s.ext.Name, err)
	}
	return nil
}

func decodePayload[T any](codec Codec[T], raw *runtime.RawExtension, what string) (*T, error) {
	if raw == nil {
		return nil, nil
	}
	if codec == nil {
		return nil, fmt.Errorf("%s has a payload, but the extension has no codec for it", what)
	}
	v, err := codec.Decode(raw.Raw)
	if err != nil {
		return nil, fmt.Errorf("decode %s payload: %w", what, err)
	}
	return v, nil
}

func encodePayload[T any](codec Codec[T], v *T, what string) (*runtime.RawExtension, error) {
	if v == nil {
		return nil, nil
	}
	if codec == nil {
		return nil, fmt.Errorf("%s has state, but the extension has no codec for it", what)
	}
	raw, err := codec.Encode(v)
	if err != nil {
		return nil, fmt.Errorf("encode %s payload: %w", what, err)
	}
	return rawExtension(raw), nil
}

func eachPayload(core *api.Checkpoint, f func(**runtime.RawExtension)) {
	f(&core.Driver)
	for i := range core.PreparedClaims {
		c := &core.PreparedClaims[i]
		f(&c.Driver)
		for j := range c.Devices {
			f(&c.Devices[j].Driver)
		}
	}
}

func hasPayloads(core *api.Checkpoint) bool {
	found := false
	eachPayload(core, func(p **runtime.RawExtension) { found = found || *p != nil })
	return found
}

func clearPayloads(core *api.Checkpoint) {
	if core != nil {
		eachPayload(core, func(p **runtime.RawExtension) { *p = nil })
	}
}

func rawOf(re *runtime.RawExtension) json.RawMessage {
	if re == nil {
		return nil
	}
	return re.Raw
}

// rawExtension wraps a payload; an absent or null payload is no payload.
func rawExtension(raw json.RawMessage) *runtime.RawExtension {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return &runtime.RawExtension{Raw: raw}
}

// Update reads the checkpoint, applies mutate and writes the result once, so a
// driver can record all claims of one kubelet call with one write. Nothing is
// written if mutate returns an error.
func (s *Store[N, C, D]) Update(mutate func(*Checkpoint[N, C, D]) error) error {
	cp, err := s.Read()
	if err != nil {
		return err
	}
	if err := mutate(cp); err != nil {
		return err
	}
	return s.Write(cp)
}

// Write atomically replaces the checkpoint file with cp as v2: it writes a
// temp file in the same directory, syncs it, renames it over the checkpoint
// and syncs the directory. An empty DriverName is set to the store's driver.
func (s *Store[N, C, D]) Write(cp *Checkpoint[N, C, D]) error {
	// The typed fields stay the source of the driver state.
	defer func() { clearPayloads(cp.Core) }()
	if err := s.prepareWrite(cp); err != nil {
		return err
	}
	return s.writeFile(cp.Core)
}

func (s *Store[N, C, D]) prepareWrite(cp *Checkpoint[N, C, D]) error {
	if cp.Core == nil {
		cp.Core = &api.Checkpoint{}
	}
	switch cp.Core.DriverName {
	case "":
		cp.Core.DriverName = s.driverName
	case s.driverName:
	default:
		return fmt.Errorf("checkpoint has driverName %q, expected %q", cp.Core.DriverName, s.driverName)
	}
	if err := uniqueClaims(cp.Core); err != nil {
		return err
	}
	return s.encodePayloads(cp)
}

// uniqueClaims checks that claims are keyed by UID, as the API list is.
func uniqueClaims(core *api.Checkpoint) error {
	seen := make(map[types.UID]struct{}, len(core.PreparedClaims))
	for i := range core.PreparedClaims {
		uid := core.PreparedClaims[i].UID
		if _, dup := seen[uid]; dup {
			return fmt.Errorf("duplicate claim %q", uid)
		}
		seen[uid] = struct{}{}
	}
	return nil
}

func (s *Store[N, C, D]) encodePayloads(cp *Checkpoint[N, C, D]) error {
	core := cp.Core
	if s.ext == nil {
		if core.Extension != nil || hasPayloads(core) || cp.Node != nil || len(cp.Claims) > 0 || len(cp.Devices) > 0 {
			return errors.New("checkpoint has driver state, but the store has no extension")
		}
		return nil
	}
	if err := s.validate(cp); err != nil {
		return err
	}
	core.Extension = &api.ExtensionRef{Name: s.ext.Name, Version: int32(s.ext.Version)}
	var err error
	if core.Driver, err = encodePayload(s.ext.Node, cp.Node, "node"); err != nil {
		return err
	}
	for i := range core.PreparedClaims {
		c := &core.PreparedClaims[i]
		if c.Driver, err = encodePayload(s.ext.Claim, cp.Claims[c.UID], "claim "+string(c.UID)); err != nil {
			return err
		}
		devices := cp.Devices[c.UID]
		if len(devices) > len(c.Devices) {
			return fmt.Errorf("claim %s has %d device payloads for %d devices", c.UID, len(devices), len(c.Devices))
		}
		for j := range c.Devices {
			var d *D
			if j < len(devices) {
				d = devices[j]
			}
			if c.Devices[j].Driver, err = encodePayload(s.ext.Device, d, fmt.Sprintf("claim %s device %d", c.UID, j)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store[N, C, D]) writeFile(core *api.Checkpoint) (err error) {
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, "tmp-checkpoint-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	defer func() {
		if err1 := tmp.Close(); err1 != nil && !errors.Is(err1, fs.ErrClosed) && err == nil {
			err = fmt.Errorf("close temp file: %w", err1)
		}
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := s.encoder.Encode(core, tmp); err != nil {
		return fmt.Errorf("encode to temp file %s: %w", tmp.Name(), err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("rename %s to %s: %w", tmp.Name(), s.path, err)
	}
	// The new content is visible now; an error here means the rename may
	// not survive a power loss.
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("sync directory %s: %w", dir, err)
	}
	return nil
}

// syncDir fsyncs a directory so a rename in it is durable. A variable so
// tests can observe it.
var syncDir = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}
