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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	cdispec "tags.cncf.io/container-device-interface/specs-go"

	api "github.com/Project-HAMi/dra-lib/api/checkpoint/v1"
)

// slowQuantity matches quantities with a large negative exponent, for which
// resource.ParseQuantity in k8s.io/apimachinery takes minutes: a JSON decode of
// "1e-2100000000" does not finish. Such inputs are skipped so the fuzz
// workers keep running.
var slowQuantity = regexp.MustCompile(`[eE]-0*[0-9]{6,}`)

var legacyFixtures = []string{
	"testdata/legacy-amd.json",
	"testdata/legacy-ascend.json",
	"testdata/legacy-nvidia.json",
	"testdata/legacy-nvidia-v1.json",
}

func fuzzStore(t testing.TB, driverName string) *Store {
	t.Helper()
	s, err := NewStore(filepath.Join(t.TempDir(), "checkpoint.json"), Options{Group: testGroup, DriverName: driverName})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// FuzzDecodeV1 decodes arbitrary bytes as a v1 checkpoint: it must not panic,
// and a decoded checkpoint must survive encode+decode unchanged.
func FuzzDecodeV1(f *testing.F) {
	s := fuzzStore(f, testDriver)
	for _, fixture := range legacyFixtures {
		legacy, err := os.ReadFile(fixture)
		if err != nil {
			f.Fatal(err)
		}
		cp, err := readLegacy(legacy)
		if err != nil {
			f.Fatal(err)
		}
		cp.DriverName = testDriver
		var buf bytes.Buffer
		if err := s.encoder.Encode(cp, &buf); err != nil {
			f.Fatal(err)
		}
		f.Add(buf.Bytes())
	}
	f.Add([]byte(`{"apiVersion":"` + testGroup + `/v1","kind":"Checkpoint","driverName":"` + testDriver + `"}`))
	f.Add([]byte(`{}`))
	// A quantity for which Quantity.Cmp does not finish.
	f.Add([]byte(`{"apiVersion":"` + testGroup + `/v1","kind":"Checkpoint","driverName":"` + testDriver + `","preparedClaims":[{"uid":"a","devices":[{"device":{"poolName":"p","deviceName":"d"},"partition":{"type":"Soft","memory":"e2100000000"}}]}]}`))
	f.Add([]byte(`null`))

	f.Fuzz(func(t *testing.T, data []byte) {
		if isLegacy(data) || slowQuantity.Match(data) {
			return // FuzzLegacy covers legacy input.
		}
		first, err := s.decode(data)
		if err != nil {
			return
		}
		// Compare encoded bytes, not objects: Quantity.Cmp does not finish
		// for quantities with huge exponents.
		var once, twice bytes.Buffer
		if err := s.encoder.Encode(first, &once); err != nil {
			t.Fatalf("encode a decoded checkpoint: %v", err)
		}
		second, err := s.decode(once.Bytes())
		if err != nil {
			t.Fatalf("decode an encoded checkpoint: %v\n%s", err, once.Bytes())
		}
		if err := s.encoder.Encode(second, &twice); err != nil {
			t.Fatalf("encode the round-tripped checkpoint: %v", err)
		}
		if !bytes.Equal(once.Bytes(), twice.Bytes()) {
			t.Fatalf("round trip changed the checkpoint:\n%s\n%s", once.Bytes(), twice.Bytes())
		}
	})
}

// FuzzLegacy reads arbitrary bytes as a legacy checkpointmanager file: it
// must not panic, a bad checksum or bad JSON is an error and leaves the file
// alone, and valid input is migrated to the current format.
func FuzzLegacy(f *testing.F) {
	for _, fixture := range legacyFixtures {
		legacy, err := os.ReadFile(fixture)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(legacy)
		f.Add(bytes.Replace(legacy, []byte(`"pool_name":"node-a"`), []byte(`"pool_name":"node-b"`), 1))
	}
	helper := &legacyTestCheckpoint{V1: &legacyTestClaimsV1{PreparedClaims: map[string][]*legacyTestDevice{
		"uid-a": {{RequestNames: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", ContainerEdits: &cdispec.ContainerEdits{Env: []string{"A=1"}}}},
	}}}
	if data, err := helper.marshal(); err == nil {
		f.Add(data)
	}
	f.Add([]byte(`{"checksum":0}`))
	f.Add([]byte(`{"checksum":"x","v1":[]}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		if !isLegacy(data) || slowQuantity.Match(data) {
			return
		}
		s := fuzzStore(t, testDriver)
		if err := os.WriteFile(s.path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		verifyErr := verifyLegacyChecksums(data)
		got, err := s.Read()
		if err != nil {
			after, readErr := os.ReadFile(s.path)
			if readErr != nil || !bytes.Equal(after, data) {
				t.Fatalf("a rejected legacy checkpoint was modified: %v", err)
			}
			return
		}
		if verifyErr != nil {
			t.Fatalf("legacy checkpoint with a bad checksum was accepted: %v", verifyErr)
		}
		again, err := s.Read()
		if err != nil {
			t.Fatalf("read the migrated checkpoint: %v", err)
		}
		// Compare encoded bytes: Quantity.Cmp does not finish for quantities
		// with huge exponents, which a legacy claim status can carry.
		var gotData, againData bytes.Buffer
		if err := s.encoder.Encode(got, &gotData); err != nil {
			t.Fatal(err)
		}
		if err := s.encoder.Encode(again, &againData); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotData.Bytes(), againData.Bytes()) {
			t.Fatalf("migrated checkpoint reads back differently:\n%s\n%s", gotData.Bytes(), againData.Bytes())
		}
	})
}

// FuzzRoundTrip writes a checkpoint built from fuzzed fields and reads it
// back; a store for another driver must refuse it.
func FuzzRoundTrip(f *testing.F) {
	f.Add("uid-1", "uid-2", testDriver, "gpu-0", "gpu-1", int32(1), int32(50), "1g.10gb", int64(4<<30), "A=1", "/dev/nvidia0", "nps4")
	f.Add("", "", "x", "", "", int32(-1), int32(0), "", int64(0), "", "", "")

	f.Fuzz(func(t *testing.T, uid1, uid2, driverName, device1, device2 string, slot, cores int32, profile string, memory int64, env, devicePath, mode string) {
		// Kubernetes API strings are UTF-8; JSON replaces invalid bytes.
		for _, s := range []string{uid1, uid2, driverName, device1, device2, profile, env, devicePath, mode} {
			if !utf8.ValidString(s) {
				return
			}
		}
		if driverName == "" {
			return
		}
		checkpoint := &api.Checkpoint{
			DriverName: driverName,
			NodeBootID: uid2,
			Partitioning: &api.NodePartitioning{
				Modes: []api.PartitionMode{{Device: device1, Kind: api.PartitionModeKindMemory, Mode: mode}},
				AMD:   &api.AMDNodePartitioning{AssignedSlots: []api.AMDAssignedSlot{{GPUIndex: slot, ShareKey: uid1, Slot: slot}}},
			},
			PreparedClaims: []api.PreparedClaim{
				{
					UID:   types.UID(uid1),
					State: api.PrepareStateCompleted,
					Devices: []api.PreparedDevice{{
						Device:         api.Device{Requests: []string{profile}, PoolName: driverName, DeviceName: device1, CDIDeviceIDs: []string{device2}},
						ContainerEdits: &api.ContainerEdits{ContainerEdits: cdispec.ContainerEdits{Env: []string{env}, DeviceNodes: []*cdispec.DeviceNode{{Path: devicePath}}}},
						Partition:      &api.Partition{Type: api.PartitionTypeHard, Profile: profile, ParentDevice: device2, Cores: &cores, AMD: &api.AMDPartition{Slot: &slot}},
						AMD:            &api.AMDDevice{ShareKey: uid2},
					}},
				},
				{
					UID: types.UID(uid2),
					Devices: []api.PreparedDevice{{
						Device:    api.Device{DeviceName: device2},
						Partition: &api.Partition{Type: api.PartitionTypeSoft, NVIDIA: &api.NVIDIAPartition{GIID: slot, CIID: cores, MIGUUID: uid1}},
						NVIDIA:    &api.NVIDIADevice{Group: slot, Type: api.NVIDIADeviceTypeMIG, UUID: device1},
					}},
				},
			},
		}
		// Memory is built from bytes: quantities parsed from arbitrary strings
		// can have exponents for which Quantity.Cmp does not finish.
		checkpoint.PreparedClaims[0].Devices[0].Partition.Memory = resource.NewQuantity(memory, resource.BinarySI)

		s := fuzzStore(t, driverName)
		if err := s.Write(checkpoint); err != nil {
			t.Fatalf("write: %v", err)
		}
		got, err := s.Read()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if !equality.Semantic.DeepEqual(checkpoint, got) {
			t.Fatalf("round trip changed the checkpoint:\n%#v\n%#v", checkpoint, got)
		}

		other, err := NewStore(s.path, Options{Group: testGroup, DriverName: driverName + "-other"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := other.Read(); err == nil || !strings.Contains(err.Error(), "driverName") {
			t.Fatalf("a checkpoint of driver %q was not refused by another driver: %v", driverName, err)
		}
	})
}
