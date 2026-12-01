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
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"testing"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/dump"
	cdispec "tags.cncf.io/container-device-interface/specs-go"

	api "github.com/fishing-agents/dra-lib/api/checkpoint/v1"
)

// The legacy side reproduces what the kubelet checkpointmanager did for the
// AMD and Ascend drivers: checksum-wrapped JSON, the checksum computed over
// the marshalled struct (marshal, hash, marshal again on write; unmarshal,
// marshal, hash on read), and a temp file that is fsynced and renamed.

type benchLegacyCheckpoint struct {
	Checksum uint64               `json:"checksum"`
	V1       *benchLegacyClaimsV1 `json:"v1,omitempty"`
}

type benchLegacyClaimsV1 struct {
	PreparedClaims map[string][]*benchLegacyDevice `json:"preparedClaims,omitempty"`
}

type benchLegacyDevice struct {
	RequestNames   []string                `json:"request_names,omitempty"`
	PoolName       string                  `json:"pool_name,omitempty"`
	DeviceName     string                  `json:"device_name,omitempty"`
	CDIDeviceIDs   []string                `json:"cdi_device_ids,omitempty"`
	ContainerEdits *cdispec.ContainerEdits `json:"ContainerEdits"`
}

func benchEdits(i int) cdispec.ContainerEdits {
	return cdispec.ContainerEdits{
		Env: []string{
			fmt.Sprintf("HIP_VISIBLE_DEVICES=%d", i), fmt.Sprintf("ROCR_VISIBLE_DEVICES=GPU-%016x", i),
			"HSA_CU_MASK=0:0-59", "GPU_DEVICE_ORDINAL=0",
		},
		DeviceNodes: []*cdispec.DeviceNode{
			{Path: "/dev/kfd"},
			{Path: fmt.Sprintf("/dev/dri/card%d", i%8)},
			{Path: fmt.Sprintf("/dev/dri/renderD%d", 128+i%8)},
		},
		Mounts: []*cdispec.Mount{
			{HostPath: "/usr/local/vgpu/libvgpu.so", ContainerPath: "/usr/local/vgpu/libvgpu.so", Options: []string{"ro", "nosuid", "nodev", "bind"}},
			{HostPath: fmt.Sprintf("/var/lib/dra/claims/%d", i), ContainerPath: "/var/lib/dra/claim", Options: []string{"rw", "bind"}},
		},
		Hooks: []*cdispec.Hook{{HookName: "createContainer", Path: "/usr/bin/cdi-hook", Args: []string{"cdi-hook", "update-ldcache", "--folder", "/usr/local/vgpu"}}},
	}
}

type benchCase struct {
	claims, devices int
}

func (c benchCase) String() string {
	return fmt.Sprintf("claims=%d/devices=%d", c.claims, c.devices)
}

// Claims per node are bounded only by the split count and maxPods: soft slices
// can be as small as 1 MB.
var benchCases = []benchCase{{1, 1}, {10, 1}, {100, 1}, {1000, 1}, {10000, 1}, {100, 8}}

func benchUID(i int) string {
	return fmt.Sprintf("8d4b5c2e-%04d-4a5b-9c1d-%012d", i%10000, i)
}

// benchClaim returns claim i with its devices in both formats.
func benchClaim(i, devices int) ([]*benchLegacyDevice, api.PreparedClaim) {
	uid := benchUID(i)
	var legacy []*benchLegacyDevice
	claim := api.PreparedClaim{UID: types.UID(uid)}
	for d := range devices {
		edits := benchEdits(i*devices + d)
		device := api.Device{
			Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: fmt.Sprintf("gpu-%d", d),
			CDIDeviceIDs: []string{fmt.Sprintf("example.com/gpu=%s-gpu-%d", uid, d)},
		}
		legacy = append(legacy, &benchLegacyDevice{
			RequestNames: device.Requests, PoolName: device.PoolName, DeviceName: device.DeviceName,
			CDIDeviceIDs: device.CDIDeviceIDs, ContainerEdits: &edits,
		})
		claim.Devices = append(claim.Devices, api.PreparedDevice{Device: device, ContainerEdits: &api.ContainerEdits{ContainerEdits: edits}})
	}
	return legacy, claim
}

func benchCheckpoints(c benchCase) (*benchLegacyCheckpoint, *api.Checkpoint) {
	legacy := &benchLegacyCheckpoint{V1: &benchLegacyClaimsV1{PreparedClaims: map[string][]*benchLegacyDevice{}}}
	current := &api.Checkpoint{DriverName: testDriver}
	for i := range c.claims {
		legacyDevices, claim := benchClaim(i, c.devices)
		legacy.V1.PreparedClaims[benchUID(i)] = legacyDevices
		current.PreparedClaims = append(current.PreparedClaims, claim)
	}
	return legacy, current
}

func benchLegacyChecksum(data []byte) uint64 {
	hash := fnv.New32a()
	_, _ = fmt.Fprintf(hash, "%v", dump.ForHash(data))
	return uint64(hash.Sum32())
}

func benchLegacyMarshal(cp *benchLegacyCheckpoint) ([]byte, error) {
	cp.Checksum = 0
	out, err := json.Marshal(cp)
	if err != nil {
		return nil, err
	}
	cp.Checksum = benchLegacyChecksum(out)
	return json.Marshal(cp)
}

func benchLegacyUnmarshal(data []byte) (*benchLegacyCheckpoint, error) {
	cp := &benchLegacyCheckpoint{}
	if err := json.Unmarshal(data, cp); err != nil {
		return nil, err
	}
	sum := cp.Checksum
	cp.Checksum = 0
	out, err := json.Marshal(cp)
	if err != nil {
		return nil, err
	}
	if benchLegacyChecksum(out) != sum {
		return nil, fmt.Errorf("checksum mismatch")
	}
	cp.Checksum = sum
	return cp, nil
}

// benchLegacyWriteFile is kubelet's filestore write: temp file, fsync, rename.
func benchLegacyWriteFile(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func benchLegacyRead(path string) (*benchLegacyCheckpoint, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return benchLegacyUnmarshal(data)
}

func benchLegacyWrite(path string, cp *benchLegacyCheckpoint) error {
	data, err := benchLegacyMarshal(cp)
	if err != nil {
		return err
	}
	return benchLegacyWriteFile(path, data)
}

func reportFileSize(b *testing.B, path string) {
	b.Helper()
	info, err := os.Stat(path)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(info.Size()), "file-bytes")
}

// Run with TMPDIR on a real filesystem; on tmpfs fsync costs nothing.

func BenchmarkWrite(b *testing.B) {
	for _, c := range benchCases {
		legacy, current := benchCheckpoints(c)
		b.Run("legacy/"+c.String(), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "checkpoint.json")
			b.ReportAllocs()
			for b.Loop() {
				if err := benchLegacyWrite(path, legacy); err != nil {
					b.Fatal(err)
				}
			}
			reportFileSize(b, path)
		})
		b.Run("v1/"+c.String(), func(b *testing.B) {
			s := benchStore(b)
			b.ReportAllocs()
			for b.Loop() {
				if err := s.Write(current); err != nil {
					b.Fatal(err)
				}
			}
			reportFileSize(b, s.path)
		})
	}
}

func BenchmarkRead(b *testing.B) {
	for _, c := range benchCases {
		legacy, current := benchCheckpoints(c)
		b.Run("legacy/"+c.String(), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "checkpoint.json")
			if err := benchLegacyWrite(path, legacy); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := benchLegacyRead(path); err != nil {
					b.Fatal(err)
				}
			}
			reportFileSize(b, path)
		})
		b.Run("v1/"+c.String(), func(b *testing.B) {
			s := benchStore(b)
			if err := s.Write(current); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.Read(); err != nil {
					b.Fatal(err)
				}
			}
			reportFileSize(b, s.path)
		})
	}
}

// BenchmarkPrepareCycle is one Prepare: read the checkpoint, record one more
// claim, write it.
func BenchmarkPrepareCycle(b *testing.B) {
	for _, c := range benchCases {
		legacy, current := benchCheckpoints(c)
		legacyClaim, claim := benchClaim(c.claims, c.devices)
		b.Run("legacy/"+c.String(), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "checkpoint.json")
			if err := benchLegacyWrite(path, legacy); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				cp, err := benchLegacyRead(path)
				if err != nil {
					b.Fatal(err)
				}
				cp.V1.PreparedClaims[string(claim.UID)] = legacyClaim
				if err := benchLegacyWrite(path, cp); err != nil {
					b.Fatal(err)
				}
			}
			reportFileSize(b, path)
		})
		b.Run("v1/"+c.String(), func(b *testing.B) {
			s := benchStore(b)
			if err := s.Write(current); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				err := s.Update(func(cp *api.Checkpoint) error {
					if last := len(cp.PreparedClaims) - 1; cp.PreparedClaims[last].UID == claim.UID {
						cp.PreparedClaims[last] = claim
						return nil
					}
					cp.PreparedClaims = append(cp.PreparedClaims, claim)
					return nil
				})
				if err != nil {
					b.Fatal(err)
				}
			}
			reportFileSize(b, s.path)
		})
	}
}

func benchStore(b *testing.B) *Store {
	s, err := NewStore(filepath.Join(b.TempDir(), "checkpoint.json"), Options{Group: testGroup, DriverName: testDriver})
	if err != nil {
		b.Fatal(err)
	}
	return s
}
