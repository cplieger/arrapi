// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors
//
// Ported to Go and modified by cplieger on 17 Dec 2026 from Sonarr's
// src/NzbDrone.Core/Parser/QualityParser.cs at commit
// cab419ade8ac7fcab5bf80394ee492abd35d5f5a (v4.0.20.3014): ParseQuality and
// ParseQualityName only as far as what a reading depends on, which is
// whether the quality is Unknown and whether ParseQualityModifiers throws.

package episode

import (
	"strings"
)

type qualityRules struct {
	version, rawHD, source, resolution, altResolution *regex
	codec, otherSource, animeBluray, animeWebDL       *regex
}

func compileQuality(t *table) qualityRules {
	return qualityRules{
		version:       mustCompile(t.qualityVersion),
		rawHD:         mustCompile(t.qualityRawHD),
		source:        mustCompile(t.qualitySource),
		resolution:    mustCompile(t.qualityResolution),
		altResolution: mustCompile(t.qualityAltResolution),
		codec:         mustCompile(t.qualityCodec),
		otherSource:   mustCompile(t.qualityOtherSource),
		animeBluray:   mustCompile(t.qualityAnimeBluray),
		animeWebDL:    mustCompile(t.qualityAnimeWebDL),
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
