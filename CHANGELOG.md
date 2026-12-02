# Changelog

All notable changes to this module are documented here. Versions follow
[semantic versioning](https://semver.org); while the module is v0, breaking Go
API changes bump the minor version. A change to the on-disk checkpoint format
needs a new checkpoint API version (with conversion), not just a new release.

## [Unreleased]

### Changed

- **Breaking:** the store writes `api/checkpoint/v2` and is generic over a
  driver extension: `NewStore[N, C, D]`, `Options[N, C, D]`,
  `Checkpoint[N, C, D]`. The core is the KEP set v2 (4381, 4817, 5075, 5304):
  claims with status and lifecycle, the kubelet device reference with
  `shareID` and `metadata`, CDI edits. Driver-only state is the typed payload
  of the driver's extension at node, claim and device level, with its own
  name, schema version, codecs, forward-only migrations and legacy readers.
  A store without an extension (`None`) keeps only the core.
- v1 files are read and converted to v2 (`v2.ConvertFromV1`): the vendor
  sections become payloads of extension version 1, keeping their v1 JSON.
  Nothing writes v1 again. A newer core or extension version, another
  extension, or payloads the store cannot decode are refused and the file is
  left alone.
- `FuzzDecodeV1` is `FuzzDecode` and reads v1 and v2.

### Added

- `api/checkpoint/v2`: the v2 types and `ConvertFromV1`.
- `checkpoint`: `Extension`, `Codec`, `JSONCodec`, `RawPayloads`, `None`,
  `ErrNotThisLayout`.
- `checkpoint.VerifyLegacyChecksums`, for a driver's `Extension.Legacy`
  readers to check a checkpointmanager file before reading it.
- `checkpoint/checkpointtest`: `FuzzExtension`, for drivers to fuzz their
  extension's codecs, migrations and legacy readers from their fixtures.

### Open questions

- Strict decoding: the core decoder and `JSONCodec` still ignore unknown
  fields (`Strict: false`), as in v0.1.0. Version checks refuse newer schemas;
  whether unknown fields within a known version should also be refused is
  undecided.

- `api/checkpoint/v1`: the state of the NVIDIA GPU and ComputeDomain kubelet
  plugins of dra-driver-nvidia-gpu that v1 could not hold: `Device.ShareID` and
  `Device.Metadata`; per NVIDIA device group `timeSliceApplied`, `mpsApplied`,
  `computeDomain` and `type`; `pciBusID` and `id` of NVIDIA devices and
  `parentPCIBusID` of MIG partitions; `PrepareAborted` claims with `abortedAt`.
  All optional, so existing v1 files stay valid.
- `checkpoint`: the legacy reader reads the checkpointmanager layouts of both
  NVIDIA plugins, including the ComputeDomain V1+V2, V1 only and 25.3.0-rc.2
  layouts.

## [0.1.0] - 2026-12-01

### Added

- `api/checkpoint/v1`: DRA kubelet plugin checkpoint API (kind `Checkpoint`,
  version `v1`, API group chosen by the caller), the only version: the store
  reads and writes it directly, without an internal version, with a common
  core (claims, prepared devices, CDI container edits, soft/hard partitions,
  node partition modes) and optional AMD and NVIDIA sections.
- `checkpoint`: `Store` with atomic writes, a `driverName` ownership check, and
  migration from the legacy kubelet checkpointmanager format (deprecated, will
  be removed in a future version).
- `Store.Update`: apply all claim changes of one kubelet call and write once
  (one encode, one fsync) instead of once per claim.
- Compact JSON on disk, and an fsync of the parent directory after the rename so
  the rename survives a power loss.
- Benchmarks for the legacy and v1 formats. Against the kubelet
  checkpointmanager, a Prepare call adding 10 claims is 40x to 55x faster from
  100 claims on the node upward; see
  [#1](https://github.com/Project-HAMi/dra-lib/issues/1).
