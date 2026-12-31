package arrapi

import "regexp"

// webPage matches the address a browser shows on a page of Sonarr's or Radarr's own,
// such as http://sonarr:8989/settings/general, with the server's address as its group.
// Every other path stays: /settings or /series/x can be the base path of a proxy.
var webPage = regexp.MustCompile(`^([^?#]*[^/?#])/(?:settings/(?:mediamanagement|profiles|quality|customformats|indexers|downloadclients|importlists|connect|metadata|metadatasource|tags|general|ui)` +
	`|system/(?:status|tasks|backups?|updates|events|logs/files(?:/update)?)|activity/(?:history|queue|blocklist)|wanted/(?:missing|cutoffunmet)|add/(?:new|import(?:/[0-9]+)?|discover))/?$`)

// ServerAddress returns the server's address for one that a person copied from a page of
// Sonarr or Radarr: http://sonarr:8989 for http://sonarr:8989/settings/general. Any other
// text comes back as it is, a proxy's path included. It checks nothing,
// so the text can still hold a password or a key: show or store it only once New or Check
// has taken it. New does the same to its baseURL.
func ServerAddress(raw string) string { return webPage.ReplaceAllString(raw, "$1") }
