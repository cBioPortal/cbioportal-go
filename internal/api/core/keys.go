package core

import (
	"encoding/base64"
	"strings"
)

// UniqueKey mirrors cBioPortal's Encoder.calculateBase64(id, studyId) as used
// by UniqueKeyInterceptor: standard base64 without padding of "<id>:<studyId>".
func UniqueKey(studyID, id string) string {
	return base64.RawStdEncoding.EncodeToString([]byte(id + ":" + studyID))
}

// DecodeUniqueKey reverses UniqueKey, returning (studyId, id). ok is false if
// the key is not valid base64 or lacks the ':' separator. The study id is the
// part after the last ':' (study ids never contain one; entity ids may).
func DecodeUniqueKey(key string) (studyID, id string, ok bool) {
	b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(key, "="))
	if err != nil {
		return "", "", false
	}
	s := string(b)
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return "", "", false
	}
	return s[i+1:], s[:i], true
}

// AnyUndecodableKey reports whether a key is not base64 at all. Java decodes
// every key of a samples or patients filter with the JDK's strict decoder,
// and the failure is a 500; a key that decodes but names nothing is skipped.
func AnyUndecodableKey(keys []string) bool {
	for _, k := range keys {
		if _, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(k, "=")); err != nil {
			return true
		}
	}
	return false
}
