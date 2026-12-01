# hami-dra-lib

Shared Go library for the [HAMi](https://project-hami.io) DRA drivers
(amd-dra-driver, ascend-dra-driver, k8s-dra-driver).

- `checkpoint`: versioned kubelet plugin checkpoint API
  (`checkpoint.internal.project-hami.io/v1`), atomic read/write, and migration
  from the legacy kubelet checkpointmanager format (removed in HAMi 2.13).
- Common partition model (soft and hard partitions, vendor details per vendor).

Depends only on k8s.io/apimachinery and the CDI spec, so drivers don't pull in
k8s.io/kubernetes.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Licensed under [Apache-2.0](LICENSE).
