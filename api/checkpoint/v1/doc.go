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

// +k8s:deepcopy-gen=package

// Package v1 is the checkpoint API: kind Checkpoint, version v1, in an API
// group the caller chooses. Changes follow the Kubernetes [API changes]
// guidelines.
//
// v1 is the only version on purpose, so the store reads and writes v1 directly
// with no internal version or conversion. When a v2 is needed, add the v2
// types with generated conversion to and from v1, register both in
// install.NewScheme, and have the store decode either version into the newest
// one, so existing v1 files keep reading. If more than two versions have to
// coexist, reintroduce an internal hub version then (the Kubernetes
// internal+versioned pattern). A driver-visible type change is a minor
// version bump while dra-lib is v0. There is no type-alias package.
//
// [API changes]: https://github.com/kubernetes/community/blob/047598ce8b0932b9be921471dd301b6a82db210f/contributors/devel/sig-architecture/api_changes.md
package v1
