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
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	cdispec "tags.cncf.io/container-device-interface/specs-go"

	api "github.com/fishing-agents/dra-lib/api/checkpoint/v1"
)

const (
	testGroup  = "checkpoint.internal.example.com"
	testDriver = "gpu.example.com"
)

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	s, err := NewStore(path, Options{Group: testGroup, DriverName: testDriver})
	require.NoError(t, err)
	return s, path
}

func sampleCheckpoint() *api.Checkpoint {
	return &api.Checkpoint{
		DriverName: testDriver,
		NodeBootID: "boot-1",
		Partitioning: &api.NodePartitioning{
			Modes: []api.PartitionMode{{Kind: api.PartitionModeKindMemory, Mode: "nps4"}},
		},
		PreparedClaims: []api.PreparedClaim{{
			UID:   "uid-1",
			State: api.PrepareStateCompleted,
			Devices: []api.PreparedDevice{{
				Device:         api.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=uid-1-gpu-0"}},
				ContainerEdits: &api.ContainerEdits{ContainerEdits: cdispec.ContainerEdits{Env: []string{"A=1"}}},
				Partition:      &api.Partition{Type: api.PartitionTypeSoft, Cores: ptr.To[int32](50)},
			}},
		}},
	}
}

func TestReadMissingFile(t *testing.T) {
	s, path := newTestStore(t)
	cp, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, &api.Checkpoint{DriverName: testDriver}, cp)
	assert.NoFileExists(t, path)
}

func TestWriteReadRoundTrip(t *testing.T) {
	s, path := newTestStore(t)
	want := sampleCheckpoint()
	require.NoError(t, s.Write(want))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"apiVersion":"`+testGroup+`/v1"`)
	assert.Contains(t, string(data), `"kind":"Checkpoint"`)
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, want, got)

	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "temp files must not be left behind")
}

func TestWriteIsCompact(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, strings.TrimSuffix(string(data), "\n"), "\n", "checkpoint must be written on a single line")
}

func TestWriteSetsDriverName(t *testing.T) {
	s, _ := newTestStore(t)
	cp := sampleCheckpoint()
	cp.DriverName = ""
	require.NoError(t, s.Write(cp))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, testDriver, got.DriverName)
}

func TestWriteRejectsOtherDriver(t *testing.T) {
	s, path := newTestStore(t)
	cp := sampleCheckpoint()
	cp.DriverName = "other.example.com"
	assert.ErrorContains(t, s.Write(cp), "other.example.com")
	assert.NoFileExists(t, path)
}

func TestReadRejectsOtherDriver(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))
	other, err := NewStore(path, Options{Group: testGroup, DriverName: "other.example.com"})
	require.NoError(t, err)
	_, err = other.Read()
	assert.ErrorContains(t, err, testDriver)
	assert.ErrorContains(t, err, "other.example.com")
}

func TestReadRejectsMissingDriverName(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, os.WriteFile(path, []byte(`{"apiVersion":"`+testGroup+`/v1","kind":"Checkpoint"}`), 0o600))
	_, err := s.Read()
	assert.ErrorContains(t, err, "driverName")
}

func TestReadRejectsOtherGroup(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, os.WriteFile(path, []byte(`{"apiVersion":"checkpoint.internal.other.com/v1","kind":"Checkpoint","driverName":"`+testDriver+`"}`), 0o600))
	_, err := s.Read()
	assert.Error(t, err)
}

func TestReadCorrupt(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, os.WriteFile(path, []byte(`{"apiVersion":"`+testGroup+`/v1","kind":"Checkpoint","preparedClaims":`), 0o600))
	_, err := s.Read()
	assert.Error(t, err)
}

func TestNewStoreValidatesOptions(t *testing.T) {
	_, err := NewStore("checkpoint.json", Options{DriverName: testDriver})
	assert.Error(t, err)
	_, err = NewStore("checkpoint.json", Options{Group: testGroup})
	assert.Error(t, err)
}

func amdLegacyCheckpoint() *api.Checkpoint {
	return &api.Checkpoint{
		DriverName: testDriver,
		Partitioning: &api.NodePartitioning{
			Modes: []api.PartitionMode{
				{Kind: api.PartitionModeKindMemory, Mode: "nps4"},
				{Device: "0", Kind: api.PartitionModeKindCompute, Mode: "spx"},
				{Device: "1", Kind: api.PartitionModeKindCompute, Mode: "cpx"},
			},
			AMD: &api.AMDNodePartitioning{
				MemoryReload:  &api.AMDMemoryReload{Mode: "nps4", TriggeredAt: metav1.Unix(1764460800, 0)},
				AssignedSlots: []api.AMDAssignedSlot{{GPUIndex: 1, ShareKey: "claim-uid-1/part/gpu-1-cpx-nps4-0/", Slot: 1}},
			},
		},
		PreparedClaims: []api.PreparedClaim{{
			UID: "claim-uid-1",
			Devices: []api.PreparedDevice{
				{
					Device: api.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0-129", CDIDeviceIDs: []string{"amd.com/gpu=claim-uid-1-gpu-0-129"}},
					ContainerEdits: &api.ContainerEdits{ContainerEdits: cdispec.ContainerEdits{
						Env:         []string{"AMD_VISIBLE_DEVICES=0"},
						DeviceNodes: []*cdispec.DeviceNode{{Path: "/dev/dri/renderD128"}},
						Mounts:      []*cdispec.Mount{{HostPath: "/opt/hook", ContainerPath: "/opt/hook", Options: []string{"ro", "bind"}}},
					}},
					Partition: &api.Partition{Type: api.PartitionTypeSoft, AMD: &api.AMDPartition{ComputeUnits: []int32{0, 1, 2, 3}}},
					AMD:       &api.AMDDevice{ShareKey: "claim-uid-1/gpu/gpu-0-129/"},
				},
				{
					Device:    api.Device{Requests: []string{"part"}, PoolName: "node-a", DeviceName: "gpu-1-cpx-nps4-0", CDIDeviceIDs: []string{"amd.com/gpu=claim-uid-1-gpu-1-cpx-nps4-0-1"}},
					Partition: &api.Partition{Type: api.PartitionTypeHard, AMD: &api.AMDPartition{Slot: ptr.To[int32](1)}},
					AMD:       &api.AMDDevice{ShareKey: "claim-uid-1/part/gpu-1-cpx-nps4-0/"},
				},
			},
		}},
	}
}

func ascendLegacyCheckpoint() *api.Checkpoint {
	return &api.Checkpoint{
		DriverName: testDriver,
		PreparedClaims: []api.PreparedClaim{
			{UID: "claim-uid-1", Devices: []api.PreparedDevice{
				{
					Device: api.Device{Requests: []string{"npu"}, PoolName: "node-a", DeviceName: "npu-0", CDIDeviceIDs: []string{"ascend.project-hami.io/npu=claim-uid-1-npu-0"}},
					ContainerEdits: &api.ContainerEdits{ContainerEdits: cdispec.ContainerEdits{
						Env:         []string{"ASCEND_VISIBLE_DEVICES=0"},
						DeviceNodes: []*cdispec.DeviceNode{{Path: "/dev/davinci0"}},
					}},
				},
				{Device: api.Device{Requests: []string{"vnpu"}, PoolName: "node-a", DeviceName: "npu-1-vir02", CDIDeviceIDs: []string{"ascend.project-hami.io/npu=claim-uid-1-npu-1-vir02"}}},
			}},
			{UID: "claim-uid-2", Devices: []api.PreparedDevice{{Device: api.Device{PoolName: "node-a", DeviceName: "npu-2"}}}},
		},
	}
}

func nvidiaLegacyCheckpoint() *api.Checkpoint {
	dev := func(req, name string) api.Device {
		return api.Device{Requests: []string{req}, PoolName: "node-a", DeviceName: name, CDIDeviceIDs: []string{"k8s.gpu.nvidia.com/device=" + name}}
	}
	return &api.Checkpoint{
		DriverName: testDriver,
		NodeBootID: "boot-id-1",
		PreparedClaims: []api.PreparedClaim{
			{
				UID:       "claim-uid-1",
				Name:      "claim-1",
				Namespace: "default",
				State:     api.PrepareStateCompleted,
				Status: &resourcev1.ResourceClaimStatus{Allocation: &resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{
					Results: []resourcev1.DeviceRequestAllocationResult{{Request: "gpu", Driver: "hami-core-gpu.project-hami.io", Pool: "node-a", Device: "gpu-0"}},
				}}},
				Devices: []api.PreparedDevice{
					{Device: dev("hami", "hami-gpu-1"), Partition: &api.Partition{Type: api.PartitionTypeSoft}, NVIDIA: &api.NVIDIADevice{Group: 0, Type: api.NVIDIADeviceTypeGPU, UUID: "GPU-bbbb"}},
					{Device: dev("gpu", "gpu-0"), NVIDIA: &api.NVIDIADevice{Group: 0, Type: api.NVIDIADeviceTypeGPU, UUID: "GPU-aaaa"}},
					{
						Device: dev("mig", "gpu-1-mig-1g10gb-2"),
						Partition: &api.Partition{Type: api.PartitionTypeHard, ParentDevice: "GPU-dddd",
							NVIDIA: &api.NVIDIAPartition{ParentMinor: 1, GIID: 2, CIID: 0, MIGUUID: "MIG-cccc"}},
						NVIDIA: &api.NVIDIADevice{Group: 1, Type: api.NVIDIADeviceTypeMIG},
					},
					{Device: dev("vfio", "gpu-3-vfio"), NVIDIA: &api.NVIDIADevice{Group: 1, Type: api.NVIDIADeviceTypeVFIO, UUID: "GPU-eeee"}},
				},
				NVIDIA: &api.NVIDIAClaim{Groups: []api.NVIDIADeviceGroup{{}, {MPSControlDaemonID: "mps-claim-uid-1"}}},
			},
			{UID: "claim-uid-2", Name: "claim-2", Namespace: "team-a", State: api.PrepareStateStarted},
		},
	}
}

// nvidiaV1LegacyCheckpoint is the oldest format: completed claims only, no
// names or boot ID.
func nvidiaV1LegacyCheckpoint() *api.Checkpoint {
	cp := nvidiaLegacyCheckpoint()
	claim := cp.PreparedClaims[0]
	claim.Name, claim.Namespace = "", ""
	return &api.Checkpoint{DriverName: testDriver, PreparedClaims: []api.PreparedClaim{claim}}
}

func TestReadMigratesLegacy(t *testing.T) {
	for fixture, want := range map[string]*api.Checkpoint{
		"testdata/legacy-amd.json":       amdLegacyCheckpoint(),
		"testdata/legacy-ascend.json":    ascendLegacyCheckpoint(),
		"testdata/legacy-nvidia.json":    nvidiaLegacyCheckpoint(),
		"testdata/legacy-nvidia-v1.json": nvidiaV1LegacyCheckpoint(),
	} {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			legacy, err := os.ReadFile(fixture)
			require.NoError(t, err)
			s, path := newTestStore(t)
			require.NoError(t, os.WriteFile(path, legacy, 0o600))

			got, err := s.Read()
			require.NoError(t, err)
			assert.Equal(t, want, got)
			migrated, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Contains(t, string(migrated), `"apiVersion":"`+testGroup+`/v1"`)
			assert.NotContains(t, string(migrated), `"checksum"`)

			// Second run reads the new format and leaves the file alone.
			got, err = s.Read()
			require.NoError(t, err)
			assert.Equal(t, want, got)
			again, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, migrated, again)
		})
	}
}

func TestReadLegacyBadChecksum(t *testing.T) {
	for fixture, tamper := range map[string][2]string{
		"testdata/legacy-amd.json":       {`"activeMemoryMode":"nps4"`, `"activeMemoryMode":"nps1"`},
		"testdata/legacy-ascend.json":    {`"device_name":"npu-2"`, `"device_name":"npu-3"`},
		"testdata/legacy-nvidia.json":    {`"nodeBootID":"boot-id-1"`, `"nodeBootID":"boot-id-2"`}, // v2 checksum only
		"testdata/legacy-nvidia-v1.json": {`"giId":2`, `"giId":3`},
	} {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			legacy, err := os.ReadFile(fixture)
			require.NoError(t, err)
			tampered := []byte(strings.Replace(string(legacy), tamper[0], tamper[1], 1))
			require.NotEqual(t, legacy, tampered)
			s, path := newTestStore(t)
			require.NoError(t, os.WriteFile(path, tampered, 0o600))

			_, err = s.Read()
			assert.ErrorContains(t, err, "checksum")
			after, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, tampered, after, "a corrupt legacy checkpoint must not be overwritten")
		})
	}
}

func TestUpdateAppliesAllChangesInOneWrite(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))

	require.NoError(t, s.Update(func(cp *api.Checkpoint) error {
		cp.PreparedClaims = append(cp.PreparedClaims, api.PreparedClaim{UID: "uid-2"}, api.PreparedClaim{UID: "uid-3"})
		cp.PreparedClaims = cp.PreparedClaims[1:]
		return nil
	}))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, []api.PreparedClaim{{UID: "uid-2"}, {UID: "uid-3"}}, got.PreparedClaims)

	before, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.ErrorContains(t, s.Update(func(cp *api.Checkpoint) error {
		cp.PreparedClaims = nil
		return errors.New("prepare failed")
	}), "prepare failed")
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a failed update must not write")
}

func TestReadSeesChangesFromOtherWriters(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))
	_, err := s.Read()
	require.NoError(t, err)

	other, err := NewStore(path, Options{Group: testGroup, DriverName: testDriver})
	require.NoError(t, err)
	require.NoError(t, other.Write(&api.Checkpoint{NodeBootID: "boot-2"}))

	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, "boot-2", got.NodeBootID)
	require.NoError(t, s.Update(func(cp *api.Checkpoint) error {
		assert.Equal(t, "boot-2", cp.NodeBootID)
		return nil
	}))
}

func TestWriteSyncsDirectoryAfterRename(t *testing.T) {
	s, path := newTestStore(t)
	var synced []string
	orig := syncDir
	t.Cleanup(func() { syncDir = orig })
	syncDir = func(dir string) error {
		data, err := os.ReadFile(path)
		require.NoError(t, err, "the directory is synced after the rename")
		assert.Contains(t, string(data), `"driverName":"`+testDriver+`"`)
		synced = append(synced, dir)
		return orig(dir)
	}
	require.NoError(t, s.Write(sampleCheckpoint()))
	assert.Equal(t, []string{filepath.Dir(path)}, synced)

	syncDir = func(string) error { return errors.New("injected sync failure") }
	assert.ErrorContains(t, s.Write(sampleCheckpoint()), "injected sync failure")
}

// testdata/v1-checkpoint.json was written before the internal API version was
// removed; it must decode unchanged and be written back byte for byte.
func TestV1FileFromBeforeInternalVersionRemoval(t *testing.T) {
	want := nvidiaLegacyCheckpoint()
	amd := amdLegacyCheckpoint()
	want.Partitioning = amd.Partitioning
	want.PreparedClaims = append(want.PreparedClaims, amd.PreparedClaims...)
	want.PreparedClaims[2].UID = "claim-uid-3"

	data, err := os.ReadFile("testdata/v1-checkpoint.json")
	require.NoError(t, err)
	s, path := newTestStore(t)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, want, got)

	require.NoError(t, s.Write(got))
	written, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(data), string(written))
}

// helperLegacyCheckpoint is a device-list (AMD, Ascend) legacy checkpoint
// written with the test helper, and what it migrates to.
func helperLegacyCheckpoint(t *testing.T) ([]byte, *api.Checkpoint) {
	t.Helper()
	edits := cdispec.ContainerEdits{Env: []string{"A=1"}, DeviceNodes: []*cdispec.DeviceNode{{Path: "/dev/kfd"}}}
	legacy := &legacyTestCheckpoint{V1: &legacyTestClaimsV1{PreparedClaims: map[string][]*legacyTestDevice{
		"uid-b": {{PoolName: "node-a", DeviceName: "gpu-1"}},
		"uid-a": {{RequestNames: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=uid-a"}, ContainerEdits: &edits}},
	}}}
	data, err := legacy.marshal()
	require.NoError(t, err)
	return data, &api.Checkpoint{
		DriverName: testDriver,
		PreparedClaims: []api.PreparedClaim{
			{UID: "uid-a", Devices: []api.PreparedDevice{{
				Device:         api.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=uid-a"}},
				ContainerEdits: &api.ContainerEdits{ContainerEdits: edits},
			}}},
			{UID: "uid-b", Devices: []api.PreparedDevice{{Device: api.Device{PoolName: "node-a", DeviceName: "gpu-1"}}}},
		},
	}
}

func TestReadMigratesHelperLegacy(t *testing.T) {
	data, want := helperLegacyCheckpoint(t)
	s, path := newTestStore(t)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestReadRejectsHelperLegacyWithBadChecksum(t *testing.T) {
	data, _ := helperLegacyCheckpoint(t)
	var cp legacyTestCheckpoint
	require.NoError(t, cp.unmarshal(data))
	tampered := bytes.Replace(data, []byte(fmt.Sprintf(`"checksum":%d`, cp.Checksum)), []byte(fmt.Sprintf(`"checksum":%d`, cp.Checksum+1)), 1)
	require.NotEqual(t, data, tampered)
	s, path := newTestStore(t)
	require.NoError(t, os.WriteFile(path, tampered, 0o600))
	_, err := s.Read()
	assert.ErrorContains(t, err, "checksum")
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, tampered, after)
}
