// Package releasename holds what a release or subtitle name yields, as
// Parsed: its Source, release group, streaming service, Cut, Resolution,
// Revision tokens, Codec families and remux token.
// Package upstream (releasename/upstream) reads a name into a Parsed with the
// release-name patterns of Sonarr, Radarr and TRaSH-Guides; this package
// holds the types alone and never imports it.
// Package number (releasename/number) reads a name's season and episodes.
//
// This package is licensed Apache-2.0. Package upstream holds code copied
// from Sonarr and Radarr and is licensed GPL-3.0-or-later (its LICENSE file).
package releasename
