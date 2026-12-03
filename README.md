# dra-lib

Shared Go library for Kubernetes DRA (Dynamic Resource Allocation) drivers.

- `api/checkpoint`: versioned kubelet plugin checkpoint API: kind `Checkpoint`
  in an API group the driver chooses (for example
  `checkpoint.internal.example.com`). `v2` is written: a vendor-neutral core
  whose fields map to the DRA KEPs 4381, 4817, 5075 and 5304, plus opaque
  driver payloads per node, claim and device. `v1` is read and converted.
- `checkpoint`: `Store` reads and atomically writes the checkpoint, refuses a
  checkpoint owned by another driver or written in a newer schema, decodes
  the driver's payloads with its `Extension`, migrates them forward, and
  migrates the legacy kubelet checkpointmanager format (deprecated, will be
  removed in a future version). The built-in legacy reader knows only the
  vendor-neutral layout; a driver reads its own layout with
  `Extension.Legacy`.
- `checkpoint/checkpointtest`: `FuzzExtension` for a driver's extension.

```go
type node struct{ Modes []string `json:"modes,omitempty"` }
type device struct{ Slot *int32 `json:"slot,omitempty"` }

store, err := checkpoint.NewStore(path, checkpoint.Options[node, checkpoint.None, device]{
	Group:      "checkpoint.internal.example.com",
	DriverName: "gpu.example.com",
	Extension: &checkpoint.Extension[node, checkpoint.None, device]{
		Name: "gpu.example.com", Version: 1,
		Node: checkpoint.JSONCodec[node]{}, Device: checkpoint.JSONCodec[device]{},
	},
})
err = store.Update(func(cp *checkpoint.Checkpoint[node, checkpoint.None, device]) error {
	// cp.Core holds the claims; cp.Node, cp.Claims, cp.Devices the driver state.
	return nil
})
```

Depends on k8s.io/apimachinery, k8s.io/api and the CDI spec only, so drivers
don't need k8s.io/kubernetes.

Releases are semver tags; see [CHANGELOG.md](CHANGELOG.md). `make generate`
regenerates the deepcopy code (`make tools` installs the generator).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Licensed under [Apache-2.0](LICENSE).
