// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package main

import "syscall"

// restrictFileMode makes everything the program creates readable by its own
// user only: the database, its snapshots, media, templates and keys.
//
// The systemd unit says the same with UMask=0077. A container, a subcommand and
// a start by hand have no unit, so the program says it itself. The static
// export is the one output meant for somebody else, and internal/export sets
// its modes explicitly.
func restrictFileMode() { syscall.Umask(0o077) }
