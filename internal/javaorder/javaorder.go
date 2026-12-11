// Package javaorder reproduces the iteration order of Java collections whose
// order shows in cBioPortal's responses and stored data.
package javaorder

import (
	"sort"
	"strings"
)

// HashMapOrder returns keys in the iteration order of a java.util.HashMap
// (default capacity, grown as it fills) they were inserted into in the given
// order.
func HashMapOrder(keys []string) []string {
	capacity := 16
	for float64(len(keys)) > 0.75*float64(capacity) {
		capacity *= 2
	}
	buckets := make([][]string, capacity)
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		i := Spread(StringHash(k)) & int32(capacity-1)
		buckets[i] = append(buckets[i], k)
	}
	out := make([]string, 0, len(seen))
	for _, b := range buckets {
		out = append(out, b...)
	}
	return out
}

// StringHash is java.lang.String.hashCode over UTF-16 code units.
func StringHash(s string) int32 {
	var h int32
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			h = 31*h + int32(0xD800+(r>>10))
			h = 31*h + int32(0xDC00+(r&0x3FF))
			continue
		}
		h = 31*h + int32(r)
	}
	return h
}

// Spread is HashMap.hash: the high bits folded into the low bits.
func Spread(h int32) int32 {
	return h ^ int32(uint32(h)>>16)
}

// HashSetOrder lists items in the order Java iterates
// `new HashSet<String>(Arrays.asList(items))`: duplicates dropped, then by
// hash bucket of the final table, and in order of insertion within a
// bucket. cbioportal-core stores study groups so.
func HashSetOrder(items []string) []string {
	// HashSet(Collection) sizes its table for the collection, at least 16
	// buckets, rounded up to a power of two; it doubles past 3/4 full.
	capacity := 16
	for want := int(float32(len(items))/0.75) + 1; capacity < want; {
		capacity *= 2
	}
	var unique []string
	seen := map[string]bool{}
	for _, s := range items {
		if seen[s] {
			continue
		}
		seen[s] = true
		unique = append(unique, s)
		if float64(len(unique)) > 0.75*float64(capacity) {
			capacity *= 2
		}
	}
	bucket := func(s string) int { return HashBucket(s, capacity) }
	sort.SliceStable(unique, func(i, j int) bool { return bucket(unique[i]) < bucket(unique[j]) })
	return unique
}

// HashBucket is the bucket of s in a Java HashMap or HashSet of the
// given capacity (a power of two). Java iterates a map by bucket, and in
// insertion order within one.
func HashBucket(s string, capacity int) int {
	h := uint32(StringHash(s))
	return int((h ^ h>>16) & uint32(capacity-1))
}

// HashSetIteration is the order Java iterates a HashSet (or HashMap)
// that the items were added to one by one, given each item's hashCode:
// by bucket of the final table (16 buckets, doubled past 3/4 full), and in
// insertion order within a bucket.
func HashSetIteration[T any](items []T, hash func(T) int32) []T {
	capacity := 16
	for float64(len(items)) > 0.75*float64(capacity) {
		capacity *= 2
	}
	out := append([]T(nil), items...)
	bucket := func(t T) uint32 {
		h := uint32(hash(t))
		return (h ^ h>>16) & uint32(capacity-1)
	}
	sort.SliceStable(out, func(i, j int) bool { return bucket(out[i]) < bucket(out[j]) })
	return out
}

// StudyGroups is a study's groups as cbioportal-core keeps them
// (CancerStudy.setGroupsInUpperCase): upper-cased, split at ";" (Java's
// String.split drops trailing empty parts) into a HashSet, and joined in that
// set's iteration order. No groups stay empty.
func StudyGroups(groups string) string {
	if groups == "" {
		return ""
	}
	parts := strings.Split(strings.ToUpper(groups), ";")
	for len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return strings.Join(HashSetOrder(parts), ";")
}
