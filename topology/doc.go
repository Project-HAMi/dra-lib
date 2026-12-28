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

// Package topology defines vendor-neutral Kubernetes DRA device topology
// attributes, a lightweight PCIe switch discovery helper, and ResourceClaim
// builders.
//
// Kubernetes DRA separates single-device filtering (CEL selectors) from
// multi-device co-location (DeviceConstraint.MatchAttribute). Because
// MatchAttribute accepts a single fully-qualified attribute name with no
// disjunction across vendor domains, heterogeneous schedulers and inference
// orchestrators (such as LWS or llm-d) need a shared vocabulary that every
// vendor DRA driver publishes in its ResourceSlices.
//
// This package layers two namespaces without duplicating upstream discovery:
//
//   - resource.kubernetes.io/* — standard Kubernetes attributes (pcieRoot,
//     pciBusID, numaNode), referenced as constants so drivers can keep using
//     k8s.io/dynamic-resource-allocation/deviceattribute for sysfs discovery.
//   - <domain>/* (defaulting to topology.hami.io/*) — vendor-neutral
//     accelerator topology and partitioning attributes (fabricDomain,
//     interconnectDomain, interconnectType, pcieSwitch, physicalDevice,
//     partitionType) covering NVLink/NVSwitch, Ascend HCCS, MetaX MetaXLink,
//     AMD xGMI, and PCIe switch hierarchies.
//
// Like the checkpoint package's configurable API group, drivers outside the
// HAMi namespace can construct a custom Schema via NewSchema("topology.example.com")
// and reuse all validation, attribute merging, and claim-building helpers.
//
// All attribute identifiers follow Kubernetes DRA validation rules: DNS
// subdomain (<= 63 chars) + "/" + C identifier (<= 32 chars, camelCase, no
// hyphens), and string values <= 64 bytes.
package topology
