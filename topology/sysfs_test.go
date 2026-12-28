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

package topology

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSyntheticPCIDevice(t *testing.T, sysRoot, devRelPath, pciBusID string) {
	t.Helper()
	devDir := filepath.Join(sysRoot, devRelPath)
	require.NoError(t, os.MkdirAll(devDir, 0o755))

	busDir := filepath.Join(sysRoot, "bus", "pci", "devices")
	require.NoError(t, os.MkdirAll(busDir, 0o755))
	linkPath := filepath.Join(busDir, pciBusID)
	relTarget, err := filepath.Rel(busDir, devDir)
	require.NoError(t, err)
	require.NoError(t, os.Symlink(relTarget, linkPath))
}

func writeSyntheticPCIeConfig(t *testing.T, sysRoot, devRelPath, pciBusID string, portType uint8) {
	t.Helper()
	setupSyntheticPCIDevice(t, sysRoot, devRelPath, pciBusID)
	cfg := make([]byte, 256)
	binary.LittleEndian.PutUint16(cfg[pciStatusOffset:pciStatusOffset+2], pciStatusCapListMask)
	cfg[pciCapPtrOffset] = 0x40
	cfg[0x40] = pciCapIDPCIe
	cfg[0x41] = 0x00
	binary.LittleEndian.PutUint16(cfg[0x42:0x44], uint16(portType)<<4)
	require.NoError(t, os.WriteFile(filepath.Join(sysRoot, devRelPath, "config"), cfg, 0o644))
}

func TestDiscoverPCIeSwitch_SharedSwitchSiblings(t *testing.T) {
	sysRoot := t.TempDir()

	// Two GPUs hanging off two downstream ports of the same PCIe switch
	// (upstream port 0000:41:00.0) under root complex pci0000:40.
	setupSyntheticPCIDevice(t, sysRoot,
		"devices/pci0000:40/0000:40:01.1/0000:41:00.0/0000:42:08.0/0000:43:00.0",
		"0000:43:00.0")
	setupSyntheticPCIDevice(t, sysRoot,
		"devices/pci0000:40/0000:40:01.1/0000:41:00.0/0000:42:10.0/0000:44:00.0",
		"0000:44:00.0")

	// A third GPU under a different PCIe switch on the same Root Complex.
	setupSyntheticPCIDevice(t, sysRoot,
		"devices/pci0000:40/0000:40:03.1/0000:45:00.0/0000:46:08.0/0000:47:00.0",
		"0000:47:00.0")

	sw0, err := DiscoverPCIeSwitch("0000:43:00.0", WithSysRoot(sysRoot))
	require.NoError(t, err)
	sw1, err := DiscoverPCIeSwitch("0000:44:00.0", WithSysRoot(sysRoot))
	require.NoError(t, err)
	sw2, err := DiscoverPCIeSwitch("0000:47:00.0", WithSysRoot(sysRoot))
	require.NoError(t, err)

	assert.Equal(t, "0000:41:00.0", sw0)
	assert.Equal(t, sw0, sw1, "sibling GPUs under the same PCIe switch must match")
	assert.Equal(t, "0000:45:00.0", sw2)
	assert.NotEqual(t, sw0, sw2)
}

func TestDiscoverPCIeSwitch_DirectRootPortOmitted(t *testing.T) {
	sysRoot := t.TempDir()

	setupSyntheticPCIDevice(t, sysRoot,
		"devices/pci0000:80/0000:80:01.0/0000:81:00.0",
		"0000:81:00.0")

	sw, err := DiscoverPCIeSwitch("0000:81:00.0", WithSysRoot(sysRoot))
	require.NoError(t, err)
	assert.Empty(t, sw, "direct root port attachment must omit pcieSwitch")
}

func TestDiscoverPCIeSwitch_Errors(t *testing.T) {
	sysRoot := t.TempDir()

	_, err := DiscoverPCIeSwitch("invalid-bdf", WithSysRoot(sysRoot))
	assert.Error(t, err)

	_, err = DiscoverPCIeSwitch("0000:99:00.0", WithSysRoot(sysRoot))
	assert.Error(t, err)

	_, err = DiscoverPCIeSwitch("0000:99:00.0", WithSysFS(nil))
	assert.Error(t, err)
}

func TestDiscoverPCIeSwitch_PlatformHostedPCIeRoot(t *testing.T) {
	sysRoot := t.TempDir()

	// ARM64 Device Tree style path: devices/platform/<controller>/pci<domain>:<bus>/...
	setupSyntheticPCIDevice(t, sysRoot,
		"devices/platform/141a0000.pcie/pci0005:00/0005:00:00.0/0005:01:00.0/0005:02:08.0/0005:03:00.0",
		"0005:03:00.0")
	setupSyntheticPCIDevice(t, sysRoot,
		"devices/platform/141a0000.pcie/pci0005:00/0005:00:00.0/0005:01:00.0/0005:02:10.0/0005:04:00.0",
		"0005:04:00.0")
	setupSyntheticPCIDevice(t, sysRoot,
		"devices/platform/141a0000.pcie/pci0005:00/0005:00:00.0/0005:05:00.0",
		"0005:05:00.0")

	sw0, err := DiscoverPCIeSwitch("0005:03:00.0", WithSysRoot(sysRoot))
	require.NoError(t, err)
	sw1, err := DiscoverPCIeSwitch("0005:04:00.0", WithSysRoot(sysRoot))
	require.NoError(t, err)
	direct, err := DiscoverPCIeSwitch("0005:05:00.0", WithSysRoot(sysRoot))
	require.NoError(t, err)

	assert.Equal(t, "0005:01:00.0", sw0)
	assert.Equal(t, sw0, sw1)
	assert.Empty(t, direct)
}

func TestDiscoverPCIeSwitch_PCIeConfigCapability(t *testing.T) {
	t.Run("onboard bridge below switch still resolves shared switch upstream port", func(t *testing.T) {
		sysRoot := t.TempDir()
		const root = "devices/pci0000:40"
		writeSyntheticPCIeConfig(t, sysRoot, root+"/0000:40:01.1", "0000:40:01.1", 0x4)                                        // Root Port
		writeSyntheticPCIeConfig(t, sysRoot, root+"/0000:40:01.1/0000:41:00.0", "0000:41:00.0", 0x5)                           // Switch Upstream
		writeSyntheticPCIeConfig(t, sysRoot, root+"/0000:40:01.1/0000:41:00.0/0000:42:08.0", "0000:42:08.0", 0x6)              // Switch Downstream
		writeSyntheticPCIeConfig(t, sysRoot, root+"/0000:40:01.1/0000:41:00.0/0000:42:08.0/0000:43:00.0", "0000:43:00.0", 0x7) // Card internal bridge
		setupSyntheticPCIDevice(t, sysRoot,
			root+"/0000:40:01.1/0000:41:00.0/0000:42:08.0/0000:43:00.0/0000:44:00.0",
			"0000:44:00.0")

		sw, err := DiscoverPCIeSwitch("0000:44:00.0", WithSysRoot(sysRoot))
		require.NoError(t, err)
		assert.Equal(t, "0000:41:00.0", sw)
	})

	t.Run("non-switch bridge hierarchy omits pcieSwitch when config is readable", func(t *testing.T) {
		sysRoot := t.TempDir()
		const root = "devices/pci0000:00"
		writeSyntheticPCIeConfig(t, sysRoot, root+"/0000:00:01.0", "0000:00:01.0", 0x4)              // Root Port
		writeSyntheticPCIeConfig(t, sysRoot, root+"/0000:00:01.0/0000:01:00.0", "0000:01:00.0", 0x7) // PCIe-to-PCI bridge
		setupSyntheticPCIDevice(t, sysRoot,
			root+"/0000:00:01.0/0000:01:00.0/0000:02:00.0",
			"0000:02:00.0")

		sw, err := DiscoverPCIeSwitch("0000:02:00.0", WithSysRoot(sysRoot))
		require.NoError(t, err)
		assert.Empty(t, sw)
	})
}
