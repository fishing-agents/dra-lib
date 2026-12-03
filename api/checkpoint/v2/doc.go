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

// +k8s:deepcopy-gen=package

// Package v2 is the checkpoint API, kind Checkpoint, version v2, in an API
// group the caller chooses. It is the version the store writes.
//
// A core version is a named set of beta/GA DRA KEPs, and every core field
// maps to a KEP of its set. v2 covers 4381 (structured parameters: the claim,
// its devices, CDI edits and the Prepare/Unprepare lifecycle), 4817 (device
// network data), 5075 (consumable capacity: ShareID) and 5304 (device
// metadata). apiVersion, driverName and the extension reference are the
// envelope. Driver-only state never goes in the core: it is the payload of a
// driver extension, stored per node, claim and device.
//
// v1 files are read through ConvertFromV1; nothing writes v1 again. A new KEP
// set is a new version with a forward conversion from this one.
package v2
