package arrapi

import "strconv"

var (
	kindWords = []string{
		"unknown", "outcome_unknown", "not_sent", "canceled", "changed", "not_api", "unsupported", "redirect",
		"refused", "unauthorized", "forbidden", "not_found", "rate_limited", "transient", "bad_answer", "no_answer",
	}
	grabWords        = []string{"", "not_cached", "unmapped", "unavailable"}
	redirectWords    = []string{"", "other_origin", "https_upgrade", "too_many"}
	unsupportedWords = []string{
		"", "v5_unreachable", "unsupported_version", "unknown_generation", "wrong_app", "not_api", "no_version_header", "damaged_answer",
	}
	checkWords = []string{"", "key", "base_path", "url", "wrong_app", "unsupported", "not_arr_api", "server"}
)

// String is the kind's word for a log field, such as "not_found".
func (k ErrorKind) String() string { return word(kindWords, int(k), "ErrorKind") }

// String is the reason's word for a log field, such as "not_cached".
func (r GrabReason) String() string { return word(grabWords, int(r), "GrabReason") }

// String is the reason's word for a log field, such as "https_upgrade".
func (r RedirectReason) String() string { return word(redirectWords, int(r), "RedirectReason") }

// String is the reason's word for a log field, such as "wrong_app".
func (r UnsupportedReason) String() string {
	return word(unsupportedWords, int(r), "UnsupportedReason")
}

// String is the reason's word for a log field, such as "base_path".
func (r CheckReason) String() string { return word(checkWords, int(r), "CheckReason") }

// word is words[i], or typ(i) for a value outside the constants.
func word(words []string, i int, typ string) string {
	if i >= 0 && i < len(words) && words[i] != "" {
		return words[i]
	}
	return typ + "(" + strconv.Itoa(i) + ")"
}
