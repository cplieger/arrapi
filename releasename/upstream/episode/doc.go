// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

// Package episode reads the season and episode facts in a release name, the
// way a given Sonarr line reads them: every rule of the line's
// ReportTitleRegex that matches, what each captures with its byte span in
// the name as given, the line's own decode of each, and which reading the
// line returns. It runs Sonarr's patterns as written in regexp2 and ports
// Sonarr's C# line by line, quirks included. It decides nothing: no pack
// verdict and no "Sonarr can place it" verdict; a consumer applies its own
// policy to the facts of the set it targets.
//
// A name a set cannot read the way its Sonarr line does is refused with a
// ReadReason, never guessed: over MaxNameLen bytes, invalid UTF-8, a rune
// outside the BMP or one whose case folding differs between the engines, or
// a call over its time budget.
//
// The package is licensed GPL-3.0-or-later; the files holding Sonarr's
// patterns or a port of its code also carry Sonarr's GPL-3.0-only grant.
package episode
