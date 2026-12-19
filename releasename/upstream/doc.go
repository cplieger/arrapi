// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

// Package upstream reads a release or subtitle name into a
// releasename.Parsed with Sonarr's episode grammar or Radarr's movie
// grammar: their source, resolution, revision, codec, release-group and
// edition patterns and TRaSH-Guides' streaming and codec custom formats,
// imported as published into patterns_gen.go by the release-patterns
// generator and run by netregex with .NET's match semantics, plus a few
// height spellings of its own: a bare bd720, bd1080 or bd2160, 640x480p,
// 3840x2160p and an upper-case 848X480.
//
// The package is licensed GPL-3.0-or-later; the files holding Sonarr's or
// Radarr's patterns or a port of their code also carry their GPL-3.0-only
// grant, and the generated table TRaSH-Guides' MIT grant
// (THIRD_PARTY_NOTICES.md).
package upstream

//go:generate go -C ../internal/cmd/release-patterns run . generate -root ../../../..
//go:generate env UPDATE_GOLDEN=1 go test -count=1 -run ^TestGoldenLabels$ .
