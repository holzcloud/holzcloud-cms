// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import "encoding/binary"

// Take the metadata out of an MP4 without moving the file.
//
// A phone video carries the same particulars as a phone photo: where it was
// taken, on what device, when. For photos they are removed on upload — the same
// rule has to hold for a video, or the farm shop publishes the coordinates of
// the barn.
//
// The catch: an MP4 refers to itself with absolute byte positions (stco/co64).
// Cutting bytes out shifts everything behind them and makes the file
// unplayable. So nothing is removed but **overwritten**: the box keeps its
// length and is afterwards called "free" — an area every player skips. Same
// length, same positions, no particulars any more.

// stripBoxes are the boxes that carry metadata rather than picture or sound.
//
// udta holds the user data — the location box ©xyz among it. meta holds the
// same in a different wrapping. Both appear inside moov, and both are optional
// for playback.
var stripBoxes = map[string]bool{"udta": true, "meta": true}

// StripMP4Metadata blanks the metadata boxes of an MP4 in place.
//
// It returns the same slice, modified. A file that is not an MP4, or one whose
// box structure does not add up, comes back untouched: this is a cleaner, not a
// validator, and a video that plays is worth more than a video that was tidied.
func StripMP4Metadata(data []byte) []byte {
	walkBoxes(data, 0, len(data), 0)
	return data
}

// walkBoxes goes through the boxes between from and to, descending into the
// containers that can hold metadata.
//
// depth bounds the recursion: a hand-made file can nest boxes as deeply as it
// likes, and this runs on an upload from outside.
func walkBoxes(data []byte, from, to, depth int) {
	if depth > 4 {
		return
	}
	for pos := from; pos+8 <= to; {
		size := uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
		name := string(data[pos+4 : pos+8])
		// header is the length of the size and the name before the content.
		header := 8

		switch size {
		case 0:
			// "to the end of the file" — nothing after it to walk.
			return
		case 1:
			// A 64-bit size follows the name. Any box may be written that
			// way, one with metadata in it as well as the film.
			if to-pos < 16 {
				return
			}
			size = binary.BigEndian.Uint64(data[pos+8 : pos+16])
			header = 16
		}
		// Compared against what is left, in the type it is read in: a value
		// converted first can turn negative and pass the check.
		if size < uint64(header) || size > uint64(to-pos) {
			// Broken or truncated: stop rather than guess.
			return
		}
		end := pos + int(size)

		if stripBoxes[name] {
			blank(data, pos, header, end)
		} else if name == "moov" || name == "trak" {
			walkBoxes(data, pos+header, end, depth+1)
		}
		pos = end
	}
}

// blank turns the box from pos to end into a free box of the same length and
// clears what was in it. The size fields stay, so every offset in the file
// stays right.
func blank(data []byte, pos, header, end int) {
	copy(data[pos+4:pos+8], "free")
	clear(data[pos+header : end])
}
