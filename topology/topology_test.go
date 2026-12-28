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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	resourcev1 "k8s.io/api/resource/v1"
)

func TestBuiltinAttributeNamesValid(t *testing.T) {
	all := []resourcev1.QualifiedName{
		AttrPCIeRoot,
		AttrPCIBusID,
		AttrNUMANode,
		AttrFabricDomain,
		AttrInterconnectDomain,
		AttrInterconnectType,
		AttrPCIeSwitch,
		AttrPhysicalDevice,
		AttrPartitionType,
	}
	for _, attr := range all {
		require.NoError(t, ValidateFullyQualifiedName(FullyQualified(attr)), "attr %q must be valid", attr)
	}

	for _, bad := range []resourcev1.QualifiedName{"noDomain", "/", "topology.hami.io/", "/pcieSwitch", "topology.hami.io/a/b", "topology.hami.io/bad-id"} {
		assert.Panics(t, func() { FullyQualified(bad) }, "FullyQualified(%q) must panic", bad)
	}
}

func TestValidateFullyQualifiedName(t *testing.T) {
	tests := []struct {
		name    string
		input   resourcev1.FullyQualifiedName
		wantErr bool
	}{
		{name: "valid hami attr", input: "topology.hami.io/interconnectDomain"},
		{name: "valid k8s attr", input: "resource.kubernetes.io/pcieRoot"},
		{name: "reject hyphen in identifier", input: "topology.hami.io/interconnect-domain", wantErr: true},
		{name: "reject missing domain", input: "interconnectDomain", wantErr: true},
		{name: "reject empty domain", input: "/interconnectDomain", wantErr: true},
		{name: "reject empty id", input: "topology.hami.io/", wantErr: true},
		{name: "reject multiple slashes", input: "topology.hami.io/a/b", wantErr: true},
		{name: "reject uppercase domain", input: "Topology.hami.io/pcieSwitch", wantErr: true},
		{name: "reject digit-leading id", input: "topology.hami.io/1switch", wantErr: true},
		{name: "reject id > 32 chars", input: resourcev1.FullyQualifiedName("topology.hami.io/" + strings.Repeat("a", 33)), wantErr: true},
		{name: "reject domain > 63 chars", input: resourcev1.FullyQualifiedName(strings.Repeat("a", 64) + "/pcieSwitch"), wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateFullyQualifiedName(tc.input)
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestHeterogeneousVendorRoundTrip(t *testing.T) {
	vendors := []struct {
		name      string
		vendorKey resourcev1.QualifiedName
		vendorVal string
		info      Info
		wantKeys  []resourcev1.QualifiedName
	}{
		{
			name:      "NVIDIA H100 NVSwitch",
			vendorKey: "gpu.nvidia.com/productName",
			vendorVal: "NVIDIA H100 80GB HBM3",
			info: Info{
				PCIBusID:           "0000:41:00.0",
				PCIeRoot:           "pci0000:40",
				NUMANode:           new(int64(0)),
				FabricDomain:       "nvl72-clique-01",
				InterconnectDomain: "nvswitch-0",
				InterconnectType:   InterconnectNVSwitch,
				PCIeSwitch:         "0000:40:01.0",
				PhysicalDevice:     "GPU-00000000-0000-0000-0000-000000000000",
				PartitionType:      PartitionTypeExclusive,
			},
			wantKeys: []resourcev1.QualifiedName{
				AttrPCIBusID, AttrPCIeRoot, AttrNUMANode,
				AttrFabricDomain, AttrInterconnectDomain, AttrInterconnectType,
				AttrPCIeSwitch, AttrPhysicalDevice, AttrPartitionType,
			},
		},
		{
			name:      "Ascend 910B HCCS vNPU",
			vendorKey: "npu.huawei.com/model",
			vendorVal: "Ascend910B",
			info: Info{
				PCIBusID:           "0000:82:00.0",
				PCIeRoot:           "pci0000:80",
				NUMANode:           new(int64(1)),
				InterconnectDomain: "hccs-mesh-0",
				InterconnectType:   InterconnectHCCS,
				PhysicalDevice:     "0000:82:00.0",
				PartitionType:      PartitionTypeHard,
			},
			wantKeys: []resourcev1.QualifiedName{
				AttrPCIBusID, AttrPCIeRoot, AttrNUMANode,
				AttrInterconnectDomain, AttrInterconnectType,
				AttrPhysicalDevice, AttrPartitionType,
			},
		},
		{
			name:      "MetaX C500 MetaXLink",
			vendorKey: "gpu.metax-tech.com/model",
			vendorVal: "MetaX C500",
			info: Info{
				PCIBusID:           "0000:c1:00.0",
				PCIeRoot:           "pci0000:c0",
				NUMANode:           new(int64(1)),
				InterconnectDomain: "metaxlink-0",
				InterconnectType:   InterconnectMetaXLink,
				PartitionType:      PartitionTypeSoft,
			},
			wantKeys: []resourcev1.QualifiedName{
				AttrPCIBusID, AttrPCIeRoot, AttrNUMANode,
				AttrInterconnectDomain, AttrInterconnectType,
				AttrPartitionType,
			},
		},
		{
			name:      "Pure PCIe card omits interconnectDomain",
			vendorKey: "gpu.example.com/model",
			vendorVal: "L40S",
			info: Info{
				PCIBusID:   "0000:1a:00.0",
				PCIeRoot:   "pci0000:17",
				PCIeSwitch: "0000:18:00.0",
				NUMANode:   new(int64(0)),
			},
			wantKeys: []resourcev1.QualifiedName{
				AttrPCIBusID, AttrPCIeRoot, AttrPCIeSwitch, AttrNUMANode,
			},
		},
	}

	for _, tc := range vendors {
		t.Run(tc.name, func(t *testing.T) {
			dev := &resourcev1.Device{
				Name: "dev-0",
				Attributes: map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{
					tc.vendorKey: {StringValue: new(tc.vendorVal)},
				},
			}
			require.NoError(t, tc.info.ApplyTo(dev))

			// Vendor attribute must be preserved.
			require.Contains(t, dev.Attributes, tc.vendorKey)
			assert.Equal(t, tc.vendorVal, *dev.Attributes[tc.vendorKey].StringValue)

			// Only populated topology attributes must be published.
			assert.Len(t, dev.Attributes, len(tc.wantKeys)+1)
			for _, k := range tc.wantKeys {
				assert.Contains(t, dev.Attributes, k)
			}

			require.NoError(t, ValidateAttributes(dev.Attributes))

			got, err := FromAttributes(dev.Attributes)
			require.NoError(t, err)
			assert.Equal(t, tc.info, got)
		})
	}
}

func TestInfoValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		info Info
	}{
		{name: "bad pciBusID", info: Info{PCIBusID: "41:00.0"}},
		{name: "uppercase pciBusID", info: Info{PCIBusID: "0000:4A:00.0"}},
		{name: "bad pcieRoot", info: Info{PCIeRoot: "0000:40"}},
		{name: "negative numaNode", info: Info{NUMANode: new(int64(-1))}},
		{name: "overflow numaNode", info: Info{NUMANode: new(int64(maxNUMANodes))}},
		{name: "invalid partitionType", info: Info{PartitionType: "mig"}},
		{name: "interconnectDomain > 64 bytes", info: Info{InterconnectDomain: strings.Repeat("x", 65)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Error(t, tc.info.Validate())
			_, err := tc.info.ToAttributes()
			assert.Error(t, err)
		})
	}
}

func TestFromAttributesAndValidateErrors(t *testing.T) {
	t.Run("wrong type for numaNode", func(t *testing.T) {
		attrs := map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{
			AttrNUMANode: {StringValue: new("0")},
		}
		_, err := FromAttributes(attrs)
		assert.Error(t, err)
	})

	t.Run("empty string attribute rejected", func(t *testing.T) {
		attrs := map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{
			AttrInterconnectDomain: {StringValue: new("")},
		}
		_, err := FromAttributes(attrs)
		assert.Error(t, err)
	})

	t.Run("hyphenated key under topology domain rejected", func(t *testing.T) {
		attrs := map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{
			"topology.hami.io/interconnect-domain": {StringValue: new("nvswitch-0")},
		}
		assert.Error(t, ValidateAttributes(attrs))
	})

	t.Run("nil device rejected by ApplyTo", func(t *testing.T) {
		assert.Error(t, (Info{}).ApplyTo(nil))
	})

	t.Run("nil map rejected by MergeInto", func(t *testing.T) {
		assert.Error(t, (Info{}).MergeInto(nil))
	})
}

func TestCustomSchemaReuse(t *testing.T) {
	_, err := NewSchema("")
	assert.Error(t, err)
	_, err = NewSchema("Invalid.Example.Com")
	assert.Error(t, err)
	_, err = NewSchema(strings.Repeat("a", 64))
	assert.Error(t, err)

	schema, err := NewSchema("topology.example.com")
	require.NoError(t, err)
	assert.Equal(t, "topology.example.com", schema.Domain())

	attrs := map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{
		"gpu.example.com/model": {StringValue: new("X100")},
	}
	info := Info{
		PCIBusID:           "0000:41:00.0",
		PCIeRoot:           "pci0000:40",
		NUMANode:           new(int64(0)),
		InterconnectDomain: "mesh-0",
		InterconnectType:   "customlink",
		PCIeSwitch:         "0000:40:01.0",
		PartitionType:      PartitionTypeExclusive,
	}

	require.NoError(t, schema.MergeInto(attrs, info))
	assert.Contains(t, attrs, resourcev1.QualifiedName("gpu.example.com/model"))
	assert.Contains(t, attrs, resourcev1.QualifiedName("topology.example.com/interconnectDomain"))
	assert.Contains(t, attrs, AttrPCIeRoot)
	assert.NotContains(t, attrs, AttrInterconnectDomain)

	require.NoError(t, schema.ValidateAttributes(attrs))

	got, err := schema.FromAttributes(attrs)
	require.NoError(t, err)
	assert.Equal(t, info, got)

	// Invalid hyphenated key under the custom schema domain must be caught.
	attrs["topology.example.com/interconnect-domain"] = resourcev1.DeviceAttribute{StringValue: new("bad")}
	assert.Error(t, schema.ValidateAttributes(attrs))
}

func TestNormalizePCIBusID(t *testing.T) {
	got, err := normalizePCIBusID("  0000:4A:1F.0 \n")
	require.NoError(t, err)
	assert.Equal(t, "0000:4a:1f.0", got)

	_, err = normalizePCIBusID("")
	assert.Error(t, err)

	_, err = normalizePCIBusID("4a:1f.0")
	assert.Error(t, err)
}
