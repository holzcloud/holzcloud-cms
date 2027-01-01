// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !unix

package main

// restrictFileMode does nothing here: without a umask, who may read a new file
// is decided by what its directory passes on. The program is deployed on Linux;
// this file keeps it compiling elsewhere.
func restrictFileMode() {}
