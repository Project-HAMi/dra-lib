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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	cdispec "tags.cncf.io/container-device-interface/specs-go"

	api "github.com/Project-HAMi/dra-lib/api/checkpoint/v1"
	apiv2 "github.com/Project-HAMi/dra-lib/api/checkpoint/v2"
)

const (
	testGroup     = "checkpoint.internal.example.com"
	testDriver    = "gpu.example.com"
	testExtension = "gpu.example.com"
)

// The test extension is version 1 of a driver extension: the payload shape
// of the v1 vendor sections (see apiv2.ConvertFromV1).
type testNode struct {
	Partitioning *api.NodePartitioning `json:"partitioning,omitempty"`
}

type testClaim struct {
	NVIDIA *api.NVIDIAClaim `json:"nvidia,omitempty"`
}

type testDevice struct {
	Partition *api.Partition    `json:"partition,omitempty"`
	AMD       *api.AMDDevice    `json:"amd,omitempty"`
	NVIDIA    *api.NVIDIADevice `json:"nvidia,omitempty"`
}

type (
	testStore      = Store[testNode, testClaim, testDevice]
	testCheckpoint = Checkpoint[testNode, testClaim, testDevice]
	testExt        = Extension[testNode, testClaim, testDevice]
)

func newTestExtension() *testExt {
	return &testExt{
		Name:    testExtension,
		Version: 1,
		Node:    JSONCodec[testNode]{},
		Claim:   JSONCodec[testClaim]{},
		Device:  JSONCodec[testDevice]{},
	}
}

func openStore(t testing.TB, path, driverName string, ext *testExt) *testStore {
	t.Helper()
	s, err := NewStore(path, Options[testNode, testClaim, testDevice]{Group: testGroup, DriverName: driverName, Extension: ext})
	require.NoError(t, err)
	return s
}

func newTestStore(t testing.TB) (*testStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	return openStore(t, path, testDriver, newTestExtension()), path
}

func seedFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

func v2File(rest string) string {
	return `{"apiVersion":"` + testGroup + `/v2","kind":"Checkpoint","driverName":"` + testDriver + `"` + rest + `}`
}

// assertRefused checks that read fails with msg and leaves the file alone.
func assertRefused(t *testing.T, read func() error, path string, data []byte, msg string) {
	t.Helper()
	assert.ErrorContains(t, read(), msg)
	assert.Equal(t, string(data), string(readFile(t, path)))
}

func readErr[N, C, D any](s *Store[N, C, D]) func() error {
	return func() error { _, err := s.Read(); return err }
}

func emptyCheckpoint() *testCheckpoint {
	return &testCheckpoint{Core: &apiv2.Checkpoint{DriverName: testDriver}, Claims: map[types.UID]*testClaim{}, Devices: map[types.UID][]*testDevice{}}
}

func sampleCheckpoint() *testCheckpoint {
	cp := emptyCheckpoint()
	cp.Core.Extension = &apiv2.ExtensionRef{Name: testExtension, Version: 1}
	cp.Core.NodeBootID = "boot-1"
	cp.Core.PreparedClaims = []apiv2.PreparedClaim{{
		UID:   "uid-1",
		State: apiv2.PrepareStateCompleted,
		Devices: []apiv2.PreparedDevice{{
			Device:         apiv2.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=uid-1-gpu-0"}, ShareID: ptr.To(types.UID("share-1"))},
			ContainerEdits: &apiv2.ContainerEdits{ContainerEdits: cdispec.ContainerEdits{Env: []string{"A=1"}}},
		}},
	}}
	cp.Node = &testNode{Partitioning: &api.NodePartitioning{Modes: []api.PartitionMode{{Kind: api.PartitionModeKindMemory, Mode: "nps4"}}}}
	cp.Devices["uid-1"] = []*testDevice{{Partition: &api.Partition{Type: api.PartitionTypeSoft, Cores: ptr.To[int32](50)}}}
	return cp
}

// typedFromV1 is what the test store reads from a v1 checkpoint once it has
// written it as v2, built field by field rather than through
// apiv2.ConvertFromV1.
func typedFromV1(in *api.Checkpoint) *testCheckpoint {
	cp := emptyCheckpoint()
	cp.Core.DriverName = in.DriverName
	cp.Core.NodeBootID = in.NodeBootID
	cp.Core.Extension = &apiv2.ExtensionRef{Name: testExtension, Version: 1}
	if in.Partitioning != nil {
		cp.Node = &testNode{Partitioning: in.Partitioning}
	}
	for _, c := range in.PreparedClaims {
		claim := apiv2.PreparedClaim{UID: c.UID, Name: c.Name, Namespace: c.Namespace, State: apiv2.PrepareState(c.State), AbortedAt: c.AbortedAt, Status: c.Status}
		if c.NVIDIA != nil {
			cp.Claims[c.UID] = &testClaim{NVIDIA: c.NVIDIA}
		}
		var devices []*testDevice
		for j, d := range c.Devices {
			dev := apiv2.PreparedDevice{Device: apiv2.Device{
				Requests: d.Device.Requests, PoolName: d.Device.PoolName, DeviceName: d.Device.DeviceName,
				CDIDeviceIDs: d.Device.CDIDeviceIDs, ShareID: d.Device.ShareID,
			}}
			if m := d.Device.Metadata; m != nil {
				dev.Device.Metadata = &apiv2.DeviceMetadata{Attributes: m.Attributes, NetworkData: m.NetworkData}
			}
			if d.ContainerEdits != nil {
				dev.ContainerEdits = &apiv2.ContainerEdits{ContainerEdits: d.ContainerEdits.ContainerEdits}
			}
			claim.Devices = append(claim.Devices, dev)
			if d.Partition != nil || d.AMD != nil || d.NVIDIA != nil {
				if devices == nil {
					devices = make([]*testDevice, len(c.Devices))
				}
				devices[j] = &testDevice{Partition: d.Partition, AMD: d.AMD, NVIDIA: d.NVIDIA}
			}
		}
		if devices != nil {
			cp.Devices[c.UID] = devices
		}
		cp.Core.PreparedClaims = append(cp.Core.PreparedClaims, claim)
	}
	return cp
}

func TestReadMissingFile(t *testing.T) {
	s, path := newTestStore(t)
	cp, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, emptyCheckpoint(), cp)
	assert.NoFileExists(t, path)
}

func TestWriteReadRoundTrip(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))
	data := string(readFile(t, path))
	assert.Contains(t, data, `"apiVersion":"`+testGroup+`/v2"`)
	assert.Contains(t, data, `"kind":"Checkpoint"`)
	assert.Contains(t, data, `"extension":{"name":"`+testExtension+`","version":1}`)
	assert.Contains(t, data, `"driver":{"partition":{"type":"Soft","cores":50}}`)
	assert.NotContains(t, strings.TrimSuffix(data, "\n"), "\n", "checkpoint must be written on a single line")
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, sampleCheckpoint(), got)

	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "temp files must not be left behind")
}

func TestWriteKeepsTypedStateAsTheSource(t *testing.T) {
	s, _ := newTestStore(t)
	cp := sampleCheckpoint()
	require.NoError(t, s.Write(cp))
	assert.Nil(t, cp.Core.PreparedClaims[0].Devices[0].Driver, "payloads live in the typed fields between writes")
	cp.Devices["uid-1"][0].Partition.Cores = ptr.To[int32](25)
	require.NoError(t, s.Write(cp))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, int32(25), *got.Devices["uid-1"][0].Partition.Cores)
}

func TestWriteDropsStateOfRemovedClaims(t *testing.T) {
	s, _ := newTestStore(t)
	cp := sampleCheckpoint()
	cp.Claims["gone"] = &testClaim{NVIDIA: &api.NVIDIAClaim{}}
	cp.Devices["gone"] = []*testDevice{{AMD: &api.AMDDevice{ShareKey: "k"}}}
	require.NoError(t, s.Write(cp))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, sampleCheckpoint(), got)
}

func TestWriteRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*testCheckpoint)
		err    string
	}{
		"too many device payloads": {func(cp *testCheckpoint) { cp.Devices["uid-1"] = append(cp.Devices["uid-1"], &testDevice{}) }, "2 device payloads for 1 devices"},
		"other driver":             {func(cp *testCheckpoint) { cp.Core.DriverName = "other.example.com" }, "other.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			s, path := newTestStore(t)
			cp := sampleCheckpoint()
			tc.mutate(cp)
			assert.ErrorContains(t, s.Write(cp), tc.err)
			assert.NoFileExists(t, path)
		})
	}
}

func TestWriteSetsDriverName(t *testing.T) {
	s, _ := newTestStore(t)
	cp := sampleCheckpoint()
	cp.Core.DriverName = ""
	require.NoError(t, s.Write(cp))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, testDriver, got.Core.DriverName)
}

func TestNewStoreValidatesOptions(t *testing.T) {
	type opts = Options[testNode, testClaim, testDevice]
	for name, o := range map[string]opts{
		"no group":            {DriverName: testDriver},
		"no driver":           {Group: testGroup},
		"extension no name":   {Group: testGroup, DriverName: testDriver, Extension: &testExt{Version: 1}},
		"extension version 0": {Group: testGroup, DriverName: testDriver, Extension: &testExt{Name: testExtension}},
		"missing migration 1": {Group: testGroup, DriverName: testDriver, Extension: &testExt{Name: testExtension, Version: 2}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewStore("checkpoint.json", o)
			assert.Error(t, err)
		})
	}
}

// Every refusal leaves the file alone: a newer driver wrote it, or another
// driver, and nothing here may drop its state.
func TestReadRefusesUnknownSchemaLoudly(t *testing.T) {
	coreOnly := func(t *testing.T, path string) func() error {
		s, err := NewStore(path, Options[None, None, None]{Group: testGroup, DriverName: testDriver})
		require.NoError(t, err)
		return readErr(s)
	}
	withExt := func(t *testing.T, path string) func() error {
		return readErr(openStore(t, path, testDriver, newTestExtension()))
	}
	otherDriver := func(t *testing.T, path string) func() error {
		return readErr(openStore(t, path, "other.example.com", newTestExtension()))
	}
	noNodeCodec := func(t *testing.T, path string) func() error {
		ext := newTestExtension()
		ext.Node = nil
		return readErr(openStore(t, path, testDriver, ext))
	}
	for name, tc := range map[string]struct {
		data  string
		store func(*testing.T, string) func() error
		err   string
	}{
		"newer core version": {
			`{"apiVersion":"` + testGroup + `/v3","kind":"Checkpoint","driverName":"` + testDriver + `"}`, withExt, "v3",
		},
		"other group": {
			`{"apiVersion":"checkpoint.internal.other.com/v2","kind":"Checkpoint","driverName":"` + testDriver + `"}`, withExt, "checkpoint.internal.other.com",
		},
		"corrupt":             {`{"apiVersion":"` + testGroup + `/v2","kind":"Checkpoint","preparedClaims":`, withExt, "decode checkpoint"},
		"missing driver name": {`{"apiVersion":"` + testGroup + `/v2","kind":"Checkpoint"}`, withExt, "driverName"},
		"other driver":        {v2File(""), otherDriver, testDriver},
		"newer extension version": {
			v2File(`,"extension":{"name":"` + testExtension + `","version":2}`), withExt, "newer than version 1",
		},
		"other extension": {
			v2File(`,"extension":{"name":"other.example.com","version":1}`), withExt, "other.example.com",
		},
		"payload without extension reference": {
			v2File(`,"driver":{"x":1}`), withExt, "without an extension reference",
		},
		"extension in a core-only store": {
			v2File(`,"extension":{"name":"` + testExtension + `","version":1}`), coreOnly, "the store has no extension",
		},
		"payload in a core-only store": {
			v2File(`,"preparedClaims":[{"uid":"a","devices":[{"device":{"poolName":"p","deviceName":"d"},"driver":{"x":1}}]}]`), coreOnly, "the store has no extension",
		},
		"v1 vendor state in a core-only store": {
			`{"apiVersion":"` + testGroup + `/v1","kind":"Checkpoint","driverName":"` + testDriver + `","partitioning":{"modes":[{"kind":"memory","mode":"nps4"}]}}`, coreOnly, "the store has no extension",
		},
		"payload at a level without a codec": {
			v2File(`,"extension":{"name":"` + testExtension + `","version":1},"driver":{"x":1}`), noNodeCodec, "no codec",
		},
		"duplicate claim in a core-only store": {
			`{"driverName":"` + testDriver + `","preparedClaims":[{},{}]}`, coreOnly, `duplicate claim ""`,
		},
		"duplicate claim": {
			v2File(`,"extension":{"name":"` + testExtension + `","version":1},"preparedClaims":[{"uid":"a"},{"uid":"a"}]`), withExt, `duplicate claim "a"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := seedFile(t, []byte(tc.data))
			assertRefused(t, tc.store(t, path), path, []byte(tc.data), tc.err)
		})
	}
}

func TestCoreOnlyStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	s, err := NewStore(path, Options[None, None, None]{Group: testGroup, DriverName: testDriver})
	require.NoError(t, err)
	cp := &Checkpoint[None, None, None]{Core: &apiv2.Checkpoint{PreparedClaims: []apiv2.PreparedClaim{{UID: "uid-1"}}}}
	require.NoError(t, s.Write(cp))
	assert.NotContains(t, string(readFile(t, path)), `"extension"`)
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, []apiv2.PreparedClaim{{UID: "uid-1"}}, got.Core.PreparedClaims)

	cp.Devices = map[types.UID][]*None{"uid-1": {{}}}
	assert.ErrorContains(t, s.Write(cp), "the store has no extension")
}

// testDeviceV2 is version 2 of the test extension: the AMD share key moved
// out of its own section.
type testDeviceV2 struct {
	Partition *api.Partition `json:"partition,omitempty"`
	ShareKey  string         `json:"shareKey,omitempty"`
}

func TestReadMigratesExtensionForward(t *testing.T) {
	path := seedFile(t, []byte(`{"apiVersion":"`+testGroup+`/v1","kind":"Checkpoint","driverName":"`+testDriver+`","preparedClaims":[{"uid":"a","devices":[`+
		`{"device":{"poolName":"p","deviceName":"d0"},"amd":{"shareKey":"k0"}},{"device":{"poolName":"p","deviceName":"d1"}}]}]}`))
	ext := &Extension[None, None, testDeviceV2]{
		Name: testExtension, Version: 2, Device: JSONCodec[testDeviceV2]{},
		Migrations: map[int]func(*RawPayloads) error{1: func(raw *RawPayloads) error {
			for uid, devices := range raw.Devices {
				for j, d := range devices {
					if d == nil {
						continue
					}
					var old testDevice
					if err := json.Unmarshal(d, &old); err != nil {
						return err
					}
					next := testDeviceV2{Partition: old.Partition}
					if old.AMD != nil {
						next.ShareKey = old.AMD.ShareKey
					}
					data, err := json.Marshal(next)
					if err != nil {
						return err
					}
					raw.Devices[uid][j] = data
				}
			}
			return nil
		}},
	}
	s, err := NewStore(path, Options[None, None, testDeviceV2]{Group: testGroup, DriverName: testDriver, Extension: ext})
	require.NoError(t, err)
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, &apiv2.ExtensionRef{Name: testExtension, Version: 2}, got.Core.Extension)
	assert.Equal(t, map[types.UID][]*testDeviceV2{"a": {{ShareKey: "k0"}, nil}}, got.Devices)

	require.NoError(t, s.Write(got))
	data := string(readFile(t, path))
	assert.Contains(t, data, `"apiVersion":"`+testGroup+`/v2"`)
	assert.Contains(t, data, `"extension":{"name":"`+testExtension+`","version":2}`)
	assert.Contains(t, data, `"driver":{"shareKey":"k0"}`)
}

func TestReadUsesExtensionLegacyReaders(t *testing.T) {
	legacy := readFile(t, "testdata/legacy-ascend.json")
	var calls []string
	ext := newTestExtension()
	ext.Legacy = []func([]byte) (*testCheckpoint, error){
		func([]byte) (*testCheckpoint, error) { calls = append(calls, "other"); return nil, ErrNotThisLayout },
		func([]byte) (*testCheckpoint, error) {
			calls = append(calls, "mine")
			return &testCheckpoint{Core: &apiv2.Checkpoint{NodeBootID: "from-extension"}}, nil
		},
	}
	got, err := openStore(t, seedFile(t, legacy), testDriver, ext).Read()
	require.NoError(t, err)
	assert.Equal(t, []string{"other", "mine"}, calls)
	assert.Equal(t, "from-extension", got.Core.NodeBootID)
	assert.Equal(t, testDriver, got.Core.DriverName)

	ext.Legacy = ext.Legacy[:1]
	got, err = openStore(t, seedFile(t, legacy), testDriver, ext).Read()
	require.NoError(t, err)
	assert.Equal(t, typedFromV1(ascendLegacyCheckpoint()), got, "the built-in reader is the fallback")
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

// testMigratesLegacy reads each legacy fixture with the built-in reader and
// through the store, which writes it as v2 once.
func testMigratesLegacy(t *testing.T, fixtures map[string]*api.Checkpoint) {
	for fixture, want := range fixtures {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			legacy := readFile(t, fixture)
			old, err := readLegacy(legacy)
			require.NoError(t, err)
			old.DriverName = testDriver
			assert.Equal(t, want, old)

			path := seedFile(t, legacy)
			s := openStore(t, path, testDriver, newTestExtension())
			got, err := s.Read()
			require.NoError(t, err)
			assert.Equal(t, typedFromV1(want), got)
			migrated := readFile(t, path)
			assert.Contains(t, string(migrated), `"apiVersion":"`+testGroup+`/v2"`)
			assert.NotContains(t, string(migrated), `"checksum"`)

			// Second run reads the new format and leaves the file alone.
			got, err = s.Read()
			require.NoError(t, err)
			assert.Equal(t, typedFromV1(want), got)
			assert.Equal(t, migrated, readFile(t, path))
		})
	}
}

func TestReadMigratesLegacy(t *testing.T) {
	testMigratesLegacy(t, map[string]*api.Checkpoint{
		"testdata/legacy-amd.json":       amdLegacyCheckpoint(),
		"testdata/legacy-ascend.json":    ascendLegacyCheckpoint(),
		"testdata/legacy-nvidia.json":    nvidiaLegacyCheckpoint(),
		"testdata/legacy-nvidia-v1.json": nvidiaV1LegacyCheckpoint(),
	})
}

func TestReadLegacyBadChecksum(t *testing.T) {
	helper, _ := helperLegacyCheckpoint(t)
	var cp legacyTestCheckpoint
	require.NoError(t, cp.unmarshal(helper))
	for name, tc := range map[string]struct {
		data     []byte
		old, new string
	}{
		"legacy-amd.json":       {readFile(t, "testdata/legacy-amd.json"), `"activeMemoryMode":"nps4"`, `"activeMemoryMode":"nps1"`},
		"legacy-ascend.json":    {readFile(t, "testdata/legacy-ascend.json"), `"device_name":"npu-2"`, `"device_name":"npu-3"`},
		"legacy-nvidia.json":    {readFile(t, "testdata/legacy-nvidia.json"), `"nodeBootID":"boot-id-1"`, `"nodeBootID":"boot-id-2"`}, // v2 checksum only
		"legacy-nvidia-v1.json": {readFile(t, "testdata/legacy-nvidia-v1.json"), `"giId":2`, `"giId":3`},
		"helper checksum":       {helper, fmt.Sprintf(`"checksum":%d`, cp.Checksum), fmt.Sprintf(`"checksum":%d`, cp.Checksum+1)},
	} {
		t.Run(name, func(t *testing.T) {
			tampered := []byte(strings.Replace(string(tc.data), tc.old, tc.new, 1))
			require.NotEqual(t, tc.data, tampered)
			path := seedFile(t, tampered)
			assertRefused(t, readErr(openStore(t, path, testDriver, newTestExtension())), path, tampered, "checksum")
		})
	}
}

func TestUpdateAppliesAllChangesInOneWrite(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))

	require.NoError(t, s.Update(func(cp *testCheckpoint) error {
		cp.Core.PreparedClaims = append(cp.Core.PreparedClaims, apiv2.PreparedClaim{UID: "uid-2"}, apiv2.PreparedClaim{UID: "uid-3"})
		cp.Core.PreparedClaims = cp.Core.PreparedClaims[1:]
		cp.Claims["uid-3"] = &testClaim{NVIDIA: &api.NVIDIAClaim{}}
		return nil
	}))
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, []apiv2.PreparedClaim{{UID: "uid-2"}, {UID: "uid-3"}}, got.Core.PreparedClaims)
	assert.Equal(t, map[types.UID]*testClaim{"uid-3": {NVIDIA: &api.NVIDIAClaim{}}}, got.Claims)
	assert.Empty(t, got.Devices, "the removed claim's device state is gone with it")

	before := readFile(t, path)
	assert.ErrorContains(t, s.Update(func(cp *testCheckpoint) error {
		cp.Core.PreparedClaims = nil
		return errors.New("prepare failed")
	}), "prepare failed")
	assert.Equal(t, before, readFile(t, path), "a failed update must not write")
}

func TestReadSeesChangesFromOtherWriters(t *testing.T) {
	s, path := newTestStore(t)
	require.NoError(t, s.Write(sampleCheckpoint()))
	_, err := s.Read()
	require.NoError(t, err)

	other := openStore(t, path, testDriver, newTestExtension())
	require.NoError(t, other.Write(&testCheckpoint{Core: &apiv2.Checkpoint{NodeBootID: "boot-2"}}))

	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, "boot-2", got.Core.NodeBootID)
	require.NoError(t, s.Update(func(cp *testCheckpoint) error {
		assert.Equal(t, "boot-2", cp.Core.NodeBootID)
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

// v1CheckpointWant is testdata/v1-checkpoint.json, a v1 file as dra-lib
// v0.1.0 wrote it.
func v1CheckpointWant() *api.Checkpoint {
	want := nvidiaLegacyCheckpoint()
	amd := amdLegacyCheckpoint()
	want.Partitioning = amd.Partitioning
	want.PreparedClaims = append(want.PreparedClaims, amd.PreparedClaims...)
	want.PreparedClaims[2].UID = "claim-uid-3"
	return want
}

// The v1 reader is pinned: testdata/v1-checkpoint.json decodes as v1, converts
// to v2 with its vendor sections as payloads of extension version 1, and is
// written as testdata/v2-from-v1-checkpoint.json.
func TestReadV1File(t *testing.T) {
	data := readFile(t, "testdata/v1-checkpoint.json")
	path := seedFile(t, data)
	s := openStore(t, path, testDriver, newTestExtension())
	got, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, typedFromV1(v1CheckpointWant()), got)
	assert.Equal(t, data, readFile(t, path), "reading a v1 file does not write")

	require.NoError(t, s.Write(got))
	assert.Equal(t, string(readFile(t, "testdata/v2-from-v1-checkpoint.json")), string(readFile(t, path)))

	again, err := s.Read()
	require.NoError(t, err)
	assert.Equal(t, typedFromV1(v1CheckpointWant()), again)
}

// helperLegacyCheckpoint is a device-list (AMD, Ascend) legacy checkpoint
// written with the test helper, and what it migrates to.
func helperLegacyCheckpoint(t *testing.T) ([]byte, *testCheckpoint) {
	t.Helper()
	edits := cdispec.ContainerEdits{Env: []string{"A=1"}, DeviceNodes: []*cdispec.DeviceNode{{Path: "/dev/kfd"}}}
	legacy := &legacyTestCheckpoint{V1: &legacyTestClaimsV1{PreparedClaims: map[string][]*legacyTestDevice{
		"uid-b": {{PoolName: "node-a", DeviceName: "gpu-1"}},
		"uid-a": {{RequestNames: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=uid-a"}, ContainerEdits: &edits}},
	}}}
	data, err := legacy.marshal()
	require.NoError(t, err)
	return data, typedFromV1(&api.Checkpoint{
		DriverName: testDriver,
		PreparedClaims: []api.PreparedClaim{
			{UID: "uid-a", Devices: []api.PreparedDevice{{
				Device:         api.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=uid-a"}},
				ContainerEdits: &api.ContainerEdits{ContainerEdits: edits},
			}}},
			{UID: "uid-b", Devices: []api.PreparedDevice{{Device: api.Device{PoolName: "node-a", DeviceName: "gpu-1"}}}},
		},
	})
}

func TestReadMigratesHelperLegacy(t *testing.T) {
	data, want := helperLegacyCheckpoint(t)
	got, err := openStore(t, seedFile(t, data), testDriver, newTestExtension()).Read()
	require.NoError(t, err)
	assert.Equal(t, want, got)
}
