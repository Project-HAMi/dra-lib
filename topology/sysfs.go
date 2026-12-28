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
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	pciStatusOffset      = 0x06
	pciStatusCapListMask = 0x0010
	pciCapPtrOffset      = 0x34
	pciCapIDPCIe         = 0x10
	pciExpFlagsOffset    = 0x02
	pciExpFlagsTypeMask  = 0x00f0
	pciExpPortUpstream   = 0x5
	pciConfigMinCapSize  = 0x40
	pciMaxCapWalkSteps   = 48
)

type discoverConfig struct {
	sysfs fs.ReadLinkFS
}

// Option configures sysfs topology discovery.
type Option func(*discoverConfig)

// WithSysFS overrides the sysfs filesystem used by DiscoverPCIeSwitch (useful
// for unit tests and synthetic topology fixtures).
func WithSysFS(sysfs fs.ReadLinkFS) Option {
	return func(cfg *discoverConfig) {
		cfg.sysfs = sysfs
	}
}

// WithSysRoot overrides the host /sys mount path (for example "/host/sys"
// inside a DaemonSet container).
func WithSysRoot(root string) Option {
	return func(cfg *discoverConfig) {
		cfg.sysfs = os.DirFS(root).(fs.ReadLinkFS)
	}
}

// DiscoverPCIeSwitch resolves the nearest shared upstream PCIe switch port BDF
// for pciBusID from Linux sysfs (/sys/bus/pci/devices/<bdf>).
//
// Upstream k8s.io/dynamic-resource-allocation/deviceattribute already discovers
// pciBusID, pcieRoot, and numaNode; this helper fills the remaining PCIe switch
// gap without duplicating upstream discovery.
//
// Example multi-GPU PCIe switch hierarchy:
//
//	GPU0: devices/pci0000:40/0000:40:01.1/0000:41:00.0/0000:42:08.0/0000:43:00.0
//	GPU1: devices/pci0000:40/0000:40:01.1/0000:41:00.0/0000:42:10.0/0000:44:00.0
//	      root     ^rootPort  ^switchUP    ^switchDP    ^endpoint
//
// Both GPUs return "0000:41:00.0" (the shared switch upstream port). Devices
// attached directly to a CPU Root Port with no intermediate switch return "", nil.
//
// Both standard ACPI paths (devices/pci<domain>:<bus>/...) and platform-hosted
// PCIe paths (devices/platform/<controller>/pci<domain>:<bus>/..., common on
// ARM64 Device Tree systems) are supported. When PCIe configuration space
// (/sys/bus/pci/devices/<bridge>/config, >= 256 bytes) is readable, ancestor
// bridges are inspected via PCIe Capability 0x10 (Device/Port Type == 0x5,
// Upstream Switch Port) so onboard PCIe bridges and virtual non-switch bridges
// are handled accurately. When config space is unavailable or truncated (for
// example in unprivileged containers), DiscoverPCIeSwitch falls back to the
// sysfs bridge-depth heuristic.
func DiscoverPCIeSwitch(pciBusID string, opts ...Option) (string, error) {
	bdf, err := normalizePCIBusID(pciBusID)
	if err != nil {
		return "", err
	}
	cfg := discoverConfig{
		sysfs: os.DirFS("/sys").(fs.ReadLinkFS),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.sysfs == nil {
		return "", errors.New("sysfs filesystem must not be nil")
	}

	sysBusPath := filepath.ToSlash(filepath.Join("bus", "pci", "devices", bdf))
	target, err := fs.ReadLink(cfg.sysfs, sysBusPath)
	if err != nil {
		return "", fmt.Errorf("read sysfs symlink %s: %w", sysBusPath, err)
	}

	target = filepath.ToSlash(target)
	if !strings.HasPrefix(target, "/") {
		target = filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(sysBusPath), target)))
	} else {
		target = strings.TrimPrefix(target, "/sys/")
		target = strings.TrimPrefix(target, "/")
	}

	parts := strings.Split(target, "/")
	if len(parts) < 3 || parts[0] != "devices" || !strings.EqualFold(parts[len(parts)-1], bdf) {
		return "", fmt.Errorf("unexpected sysfs symlink target for %s: %q", bdf, target)
	}

	rootIdx := -1
	for i := 1; i < len(parts)-1; i++ {
		if pcieRootRegexp.MatchString(strings.ToLower(parts[i])) {
			rootIdx = i
			break
		}
	}
	if rootIdx < 0 {
		return "", fmt.Errorf("unexpected sysfs symlink target for %s: %q", bdf, target)
	}

	var bridges []string
	for _, seg := range parts[rootIdx+1 : len(parts)-1] {
		lower := strings.ToLower(seg)
		if pciBDFRegexp.MatchString(lower) {
			bridges = append(bridges, lower)
		}
	}

	if len(bridges) <= 1 {
		return "", nil
	}

	// Prefer exact PCIe Capability 0x10 port-type inspection when bridge config
	// space is readable, walking from nearest ancestor bridge up to the root.
	if sw, determined := detectSwitchUpstreamFromConfig(cfg.sysfs, bridges); determined {
		return sw, nil
	}

	// Fallback path-depth heuristic when config space is inaccessible or truncated.
	if len(bridges) == 2 {
		return bridges[1], nil
	}
	return bridges[len(bridges)-2], nil
}

// detectSwitchUpstreamFromConfig inspects PCIe Capability 0x10 on each ancestor
// bridge from nearest to farthest. It returns (bdf, true) when an Upstream
// Switch Port (port type 0x5) is found, ("", true) when every bridge's PCIe
// capability was readable and none is an upstream switch port, or ("", false)
// when config space is missing/truncated and callers should fall back.
func detectSwitchUpstreamFromConfig(sysfs fs.FS, bridges []string) (string, bool) {
	allReadable := true
	for i := len(bridges) - 1; i >= 0; i-- {
		portType, ok := readPCIePortType(sysfs, bridges[i])
		if !ok {
			allReadable = false
			continue
		}
		if portType == pciExpPortUpstream {
			return bridges[i], true
		}
	}
	if allReadable {
		return "", true
	}
	return "", false
}

func readPCIePortType(sysfs fs.FS, bdf string) (uint8, bool) {
	cfgPath := filepath.ToSlash(filepath.Join("bus", "pci", "devices", bdf, "config"))
	data, err := fs.ReadFile(sysfs, cfgPath)
	if err != nil || len(data) < pciConfigMinCapSize {
		return 0, false
	}
	status := binary.LittleEndian.Uint16(data[pciStatusOffset : pciStatusOffset+2])
	if (status & pciStatusCapListMask) == 0 {
		return 0, false
	}
	capPtr := int(data[pciCapPtrOffset]) & 0xfc
	for steps := 0; capPtr >= pciConfigMinCapSize && capPtr+pciExpFlagsOffset+2 <= len(data) && steps < pciMaxCapWalkSteps; steps++ {
		if data[capPtr] == pciCapIDPCIe {
			flags := binary.LittleEndian.Uint16(data[capPtr+pciExpFlagsOffset : capPtr+pciExpFlagsOffset+2])
			return uint8((flags & pciExpFlagsTypeMask) >> 4), true
		}
		next := int(data[capPtr+1]) & 0xfc
		if next == capPtr {
			break
		}
		capPtr = next
	}
	return 0, false
}
