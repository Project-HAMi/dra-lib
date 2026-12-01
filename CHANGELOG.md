# Changelog

All notable changes to this module are documented here. Versions follow
[semantic versioning](https://semver.org); while the module is v0, breaking Go
API changes bump the minor version. A change to the on-disk checkpoint format
needs a new checkpoint API version (with conversion), not just a new release.

## [Unreleased]

## [0.1.0]

### Added

- `api/checkpoint`: versioned DRA kubelet plugin checkpoint API (kind
  `Checkpoint`, version `v1`, API group chosen by the caller) with a common
  core (claims, prepared devices, CDI container edits, soft/hard partitions,
  node partition modes) and optional AMD and NVIDIA sections.
- `checkpoint`: `Store` with atomic writes, a `driverName` ownership check, and
  migration from the legacy kubelet checkpointmanager format (deprecated, will
  be removed in a future version).
