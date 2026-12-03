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

// Package v1 is version v1 of the checkpoint API, kind Checkpoint, in an API
// group the caller chooses, as dra-lib v0.1.0 wrote it. It is decode-only:
// the store reads v1 files and converts them with v2.ConvertFromV1; nothing
// writes v1 again. The types are frozen and stay so v1 files keep reading.
// Changes followed the Kubernetes [API changes] guidelines.
//
// [API changes]: https://github.com/kubernetes/community/blob/047598ce8b0932b9be921471dd301b6a82db210f/contributors/devel/sig-architecture/api_changes.md
package v1
