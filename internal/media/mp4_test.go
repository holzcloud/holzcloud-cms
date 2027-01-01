// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"testing"
	"time"
)

func box(name string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(8+len(payload)))
	copy(out[4:8], name)
	copy(out[8:], payload)
	return out
}

// A phone video carries where it was taken. That has to disappear — and the
// file has to be playable afterwards, so exactly the same length.
func TestMP4VerliertDenAufnahmeort(t *testing.T) {
	udta := box("udta", []byte("\x00\x00\x00\x18\xa9xyz+47.3769+008.5417/"))
	moov := box("moov", append(box("mvhd", make([]byte, 100)), udta...))
	film := append(box("ftyp", []byte("isomiso2")), moov...)
	film = append(film, box("mdat", []byte("filmdaten"))...)
	vorher := len(film)

	out := StripMP4Metadata(append([]byte(nil), film...))

	if len(out) != vorher {
		t.Fatalf("length %d instead of %d — every position in the file now points to the wrong place", len(out), vorher)
	}
	if bytes.Contains(out, []byte("47.3769")) {
		t.Error("die Koordinaten stehen noch drin")
	}
	if bytes.Contains(out, []byte("udta")) {
		t.Error("the udta box is still called udta")
	}
	if !bytes.Contains(out, []byte("free")) {
		t.Error("there is no free box in its place")
	}
	// And the film itself is untouched.
	if !bytes.Contains(out, []byte("filmdaten")) || !bytes.Contains(out, []byte("isomiso2")) {
		t.Error("something was changed in the film or in the header")
	}
}

// What is not an MP4 comes back unchanged: this is a cleaning agent, not a
// check.
func TestKeinMP4BleibtUnberuehrt(t *testing.T) {
	for _, rein := range [][]byte{
		[]byte("überhaupt kein mp4"),
		{},
		{0, 0, 0, 3},
		box("moov", []byte{0, 0, 0, 99, 'u', 'd', 't', 'a'}), // the length lies
	} {
		vorher := append([]byte(nil), rein...)
		if out := StripMP4Metadata(rein); !bytes.Equal(out, vorher) {
			t.Errorf("%q was changed to %q", vorher, out)
		}
	}
}

// largeBox is a box with a 64-bit size: the 32-bit field says 1 and the size
// follows the name. declared is given apart from the payload, so that it can
// lie.
func largeBox(name string, declared uint64, payload []byte) []byte {
	out := make([]byte, 16+len(payload))
	binary.BigEndian.PutUint32(out[0:4], 1)
	copy(out[4:8], name)
	binary.BigEndian.PutUint64(out[8:16], declared)
	copy(out[16:], payload)
	return out
}

// join puts boxes behind one another in a new slice.
func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

type largeSizeCase struct {
	name string
	film []byte
	// stripped says the walk has to get past the large box to the udta behind
	// it. Without it the walk stops there and nothing changes.
	stripped bool
}

func largeSizeCases() []largeSizeCase {
	ftyp := box("ftyp", []byte("isomiso2"))
	udta := box("udta", []byte("+47.3769+008.5417/"))
	moov := box("moov", udta)
	mdat := box("mdat", []byte("filmdaten"))
	payload := []byte("filmdaten")

	// What is left from the large box to the end of the file.
	rest := uint64(16 + len(payload) + len(moov))

	cases := []largeSizeCase{
		{name: "a legitimate large box", stripped: true,
			film: join(ftyp, largeBox("mdat", uint64(16+len(payload)), payload), moov)},
		{name: "a legitimate large box inside moov", stripped: true,
			film: join(ftyp, box("moov", join(largeBox("mvhd", 16+4, make([]byte, 4)), udta)), mdat)},
		{name: "one byte more than is left inside moov",
			film: join(ftyp, box("moov", join(largeBox("mvhd", uint64(16+4+len(udta)+1), make([]byte, 4)), udta)), mdat)},
	}
	for _, declared := range []uint64{0, 15, math.MaxUint64 - 15, 1 << 63, math.MaxInt64, rest + 1} {
		cases = append(cases, largeSizeCase{
			name: fmt.Sprintf("a size of %d", declared),
			film: join(ftyp, largeBox("mdat", declared, payload), moov),
		})
	}
	return cases
}

// A box size is a number somebody else wrote. Whatever it says, the walk has to
// return, and it may only step over what is really there.
func TestMP4LargeBoxSizes(t *testing.T) {
	for _, c := range largeSizeCases() {
		t.Run(c.name, func(t *testing.T) {
			type result struct {
				out      []byte
				panicked any
			}
			done := make(chan result, 1)
			in := bytes.Clone(c.film)
			go func() {
				var r result
				defer func() {
					r.panicked = recover()
					done <- r
				}()
				r.out = StripMP4Metadata(in)
			}()

			select {
			case r := <-done:
				switch {
				case r.panicked != nil:
					t.Fatalf("panic: %v", r.panicked)
				case len(r.out) != len(c.film):
					t.Fatalf("length %d instead of %d", len(r.out), len(c.film))
				case c.stripped && bytes.Contains(r.out, []byte("47.3769")):
					t.Error("the position behind the large box is still there")
				case !c.stripped && !bytes.Equal(r.out, c.film):
					t.Errorf("%q was changed to %q", c.film, r.out)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the walk does not come to an end")
			}
		})
	}
}

// A box with a 64-bit size is a box like any other: metadata written that way,
// or inside a container written that way, comes out too.
func TestMP4LargeMetadataBoxes(t *testing.T) {
	position := []byte("+47.3769+008.5417/")
	large := func(name string, payload []byte) []byte {
		return largeBox(name, uint64(16+len(payload)), payload)
	}
	mdat := box("mdat", []byte("filmdaten"))

	cases := map[string][]byte{
		"udta":                 box("moov", large("udta", position)),
		"meta":                 box("moov", large("meta", position)),
		"udta at the top":      large("udta", position),
		"inside a large moov":  large("moov", box("udta", position)),
		"inside a large trak":  box("moov", large("trak", large("udta", position))),
		"behind a large mvhd":  box("moov", join(large("mvhd", make([]byte, 4)), large("meta", position))),
		"followed by the film": join(large("moov", large("udta", position)), mdat),
		"after a large mdat":   join(large("mdat", []byte("filmdaten")), box("moov", large("udta", position))),
	}
	for name, film := range cases {
		t.Run(name, func(t *testing.T) {
			out := StripMP4Metadata(bytes.Clone(film))

			if len(out) != len(film) {
				t.Fatalf("length %d instead of %d", len(out), len(film))
			}
			if bytes.Contains(out, position) {
				t.Errorf("the position is still there: %q", out)
			}
			for _, kind := range []string{"udta", "meta"} {
				if bytes.Contains(out, []byte(kind)) {
					t.Errorf("a box is still called %s", kind)
				}
			}
			if bytes.Contains(film, []byte("filmdaten")) && !bytes.Contains(out, []byte("filmdaten")) {
				t.Error("the film was changed")
			}
		})
	}
}

// Any bytes at all: the walk returns, the length stays, and a second run over
// the result finds nothing left to do.
func FuzzStripMP4Metadata(f *testing.F) {
	udta := box("udta", []byte("+47.3769+008.5417/"))
	f.Add(join(box("ftyp", []byte("isomiso2")),
		box("moov", join(box("mvhd", make([]byte, 100)), udta)),
		box("mdat", []byte("filmdaten"))))
	for _, c := range largeSizeCases() {
		f.Add(c.film)
	}
	f.Add(largeBox("moov", 16+16+8, largeBox("udta", 16+8, []byte("position"))))
	f.Add([]byte("überhaupt kein mp4"))
	f.Add([]byte{})
	f.Add([]byte{0, 0, 0, 3})
	f.Add(box("moov", []byte{0, 0, 0, 99, 'u', 'd', 't', 'a'}))

	f.Fuzz(func(t *testing.T, data []byte) {
		// The strip works in place, and a fuzz target must not write into its
		// argument.
		out := StripMP4Metadata(bytes.Clone(data))
		if len(out) != len(data) {
			t.Fatalf("length %d instead of %d", len(out), len(data))
		}
		if again := StripMP4Metadata(bytes.Clone(out)); !bytes.Equal(again, out) {
			t.Fatalf("a second run changed %q to %q", out, again)
		}
	})
}
