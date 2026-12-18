// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

//go:build race

package episode

// raceDetector reports a build with the race detector, which slows the
// engine 10 to 50 times.
const raceDetector = true
