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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	resourcev1 "k8s.io/api/resource/v1"
)

func TestLayeredRequest_DefaultFallback(t *testing.T) {
	base := resourcev1.DeviceSubRequest{
		DeviceClassName: "accelerator.hami.io",
		AllocationMode:  resourcev1.DeviceAllocationModeExactCount,
		Count:           4,
		Selectors: []resourcev1.DeviceSelector{
			CELSelector(CELPartitionTypes(PartitionTypeExclusive)),
		},
	}

	tiers := DefaultAffinityTiers(true)
	req, constraints, err := LayeredRequest("tp-group", base, tiers)
	require.NoError(t, err)

	assert.Equal(t, "tp-group", req.Name)
	require.Len(t, req.FirstAvailable, 5)
	// First 4 tiers carry MatchAttribute constraints; final "any" tier has none.
	require.Len(t, constraints, 4)

	wantSubNames := []string{"interconnect", "pcie-switch", "pcie-root", "numa", "any"}
	wantAttrs := []resourcev1.FullyQualifiedName{
		FullyQualified(AttrInterconnectDomain),
		FullyQualified(AttrPCIeSwitch),
		FullyQualified(AttrPCIeRoot),
		FullyQualified(AttrNUMANode),
	}

	for i, sub := range req.FirstAvailable {
		assert.Equal(t, wantSubNames[i], sub.Name)
		assert.Equal(t, "accelerator.hami.io", sub.DeviceClassName)
		assert.Equal(t, int64(4), sub.Count)
	}

	for i, c := range constraints {
		require.NotNil(t, c.MatchAttribute)
		assert.Equal(t, wantAttrs[i], *c.MatchAttribute)
		assert.Equal(t, []string{"tp-group/" + wantSubNames[i]}, c.Requests)
	}

	// Mutating one subrequest must not affect siblings (deep copy check).
	req.FirstAvailable[0].Selectors[0].CEL.Expression = "mutated"
	assert.NotEqual(t, "mutated", req.FirstAvailable[1].Selectors[0].CEL.Expression)
}

func TestLayeredRequest_Errors(t *testing.T) {
	base := resourcev1.DeviceSubRequest{DeviceClassName: "accelerator.hami.io", Count: 2}

	_, _, err := LayeredRequest("", base, DefaultAffinityTiers(false))
	assert.Error(t, err)

	_, _, err = LayeredRequest("gpu/0", base, DefaultAffinityTiers(false))
	assert.Error(t, err)

	_, _, err = LayeredRequest("TP_Group", base, DefaultAffinityTiers(false))
	assert.Error(t, err)

	_, _, err = LayeredRequest("gpu", base, []AffinityTier{
		{Name: "pcie_switch", MatchAttribute: FullyQualified(AttrPCIeSwitch)},
	})
	assert.Error(t, err)

	_, _, err = LayeredRequest("gpu", base, []AffinityTier{
		{Name: "a/b", MatchAttribute: FullyQualified(AttrPCIeSwitch)},
	})
	assert.Error(t, err)

	_, _, err = LayeredRequest("gpu", base, nil)
	assert.Error(t, err)

	_, _, err = LayeredRequest("gpu", base, []AffinityTier{
		{Name: "dup", MatchAttribute: FullyQualified(AttrPCIeRoot)},
		{Name: "dup", MatchAttribute: FullyQualified(AttrNUMANode)},
	})
	assert.Error(t, err)

	_, _, err = LayeredRequest("gpu", base, []AffinityTier{
		{Name: "bad", MatchAttribute: "topology.hami.io/interconnect-domain"},
	})
	assert.Error(t, err)

	tooMany := make([]AffinityTier, resourcev1.FirstAvailableDeviceRequestMaxSize+1)
	for i := range tooMany {
		tooMany[i] = AffinityTier{Name: "t" + string(rune('a'+i))}
	}
	_, _, err = LayeredRequest("gpu", base, tooMany)
	assert.Error(t, err)
}

func TestCELHelpers(t *testing.T) {
	assert.Equal(t,
		`"interconnectDomain" in device.attributes["topology.hami.io"]`,
		CELHasInterconnect(),
	)
	assert.Equal(t,
		`"fabricDomain" in device.attributes["topology.hami.io"]`,
		CELHasFabric(),
	)
	assert.Equal(t,
		`"interconnectType" in device.attributes["topology.hami.io"] && device.attributes["topology.hami.io"].interconnectType == "nvswitch"`,
		CELInterconnectTypes(InterconnectNVSwitch),
	)
	assert.Equal(t,
		`"interconnectType" in device.attributes["topology.hami.io"] && device.attributes["topology.hami.io"].interconnectType in ["nvswitch", "hccs", "metaxlink"]`,
		CELInterconnectTypes(InterconnectNVSwitch, InterconnectHCCS, InterconnectMetaXLink),
	)
	assert.Equal(t,
		`"partitionType" in device.attributes["topology.hami.io"] && device.attributes["topology.hami.io"].partitionType in ["exclusive", "hard"]`,
		CELPartitionTypes(PartitionTypeExclusive, PartitionTypeHard),
	)
	assert.Equal(t, "false", CELInterconnectTypes())
	for _, bad := range []resourcev1.QualifiedName{"noDomain", "/", "topology.hami.io/", "topology.hami.io/a/b"} {
		assert.Panics(t, func() { CELHasAttribute(bad) }, "CELHasAttribute(%q) must panic", bad)
	}
}

func TestCustomSchemaClaimAndCEL(t *testing.T) {
	schema, err := NewSchema("topology.example.com")
	require.NoError(t, err)

	tiers := schema.DefaultAffinityTiers(false)
	require.Len(t, tiers, 4)
	assert.Equal(t, resourcev1.FullyQualifiedName("topology.example.com/interconnectDomain"), tiers[0].MatchAttribute)
	assert.Equal(t, resourcev1.FullyQualifiedName("topology.example.com/pcieSwitch"), tiers[1].MatchAttribute)
	assert.Equal(t, FullyQualified(AttrPCIeRoot), tiers[2].MatchAttribute)
	assert.Equal(t, FullyQualified(AttrNUMANode), tiers[3].MatchAttribute)

	assert.Equal(t,
		`"interconnectDomain" in device.attributes["topology.example.com"]`,
		schema.CELHasInterconnect(),
	)
	assert.Equal(t,
		`"partitionType" in device.attributes["topology.example.com"] && device.attributes["topology.example.com"].partitionType == "exclusive"`,
		schema.CELPartitionTypes(PartitionTypeExclusive),
	)
}
