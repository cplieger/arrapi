// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors
//
// Modified by cplieger on 17 Dec 2026: ported to Go from Sonarr v4.0.20.3014
// (commit cab419ad): QualityParser.cs, listed in THIRD_PARTY_NOTICES.md.

package episode

import (
	"strings"
	"time"
)

type qualityRules struct {
	version, rawHD, source, resolution, altResolution *regex
	codec, otherSource, animeBluray, animeWebDL       *regex
}

func compileQuality(t *table, timeout time.Duration) qualityRules {
	return qualityRules{
		version:       mustCompile(t.qualityVersion, timeout),
		rawHD:         mustCompile(t.qualityRawHD, timeout),
		source:        mustCompile(t.qualitySource, timeout),
		resolution:    mustCompile(t.qualityResolution, timeout),
		altResolution: mustCompile(t.qualityAltResolution, timeout),
		codec:         mustCompile(t.qualityCodec, timeout),
		otherSource:   mustCompile(t.qualityOtherSource, timeout),
		animeBluray:   mustCompile(t.qualityAnimeBluray, timeout),
		animeWebDL:    mustCompile(t.qualityAnimeWebDL, timeout),
	}
}

// parseQuality is ParseQuality as far as it can throw: ParseQualityName's
// modifiers convert VersionRegex's version capture with Convert.ToInt32,
// which throws on a digit that is not ASCII.
func (q qualityRules) parseQuality(c *clock, name string) error {
	if isNullOrWhiteSpace(name) {
		return nil
	}
	return q.modifiers(c, normalizedQualityName(trimSpace(name)))
}

func normalizedQualityName(name string) string {
	return trimSpace(strings.ReplaceAll(name, "_", " "))
}

// modifiers is ParseQualityModifiers' throw sites. Its ProperRegex and
// RepackRegex branches convert the same capture again, so the first
// conversion decides.
func (q qualityRules) modifiers(c *clock, normalized string) error {
	m, ok, err := c.first(q.version, newText(normalized))
	if err != nil || !ok {
		return err
	}
	_, err = convertToInt32(groupString(m, "version"))
	return err
}

// known is ParseQualityName(name).Quality != Unknown. Every branch that
// returns before the last one returns a known quality, except the remux
// branch at 360p, 540p and 576p, which falls through to the resolution branch
// and is known there; so the quality is known when any branch's test holds.
// The extension lookups never decide it here: the caller passes a bracketed
// name, whose extension never ends a known one.
func (q qualityRules) known(c *clock, name string) (bool, error) {
	normalized := normalizedQualityName(name)
	if err := q.modifiers(c, normalized); err != nil {
		return false, err
	}
	t := newText(normalized)
	for _, re := range []*regex{q.rawHD, q.source, q.resolution, q.altResolution, q.animeBluray, q.animeWebDL, q.otherSource} {
		if ok, err := c.isMatch(re, t); err != nil || ok {
			return ok, err
		}
	}
	m, ok, err := c.first(q.codec, t)
	if err != nil {
		return false, err
	}
	if ok && success(m, "x264") {
		return true, nil
	}
	lower := strings.ToLower(normalized)
	return strings.Contains(normalized, "848x480") ||
		strings.Contains(lower, "1280x720") ||
		strings.Contains(lower, "1920x1080") ||
		strings.Contains(lower, "bluray720p") ||
		strings.Contains(lower, "bluray1080p") ||
		strings.Contains(lower, "bluray2160p"), nil
}
