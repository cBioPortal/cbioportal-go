package javaschema

import "sort"

// javaStringHash is Java's String.hashCode: the UTF-16 code units of s as
// a base-31 number, in int32 arithmetic.
func javaStringHash(s string) int32 {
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

// javaHashSetOrder lists items in the order Java iterates
// `new HashSet<String>(Arrays.asList(items))`: duplicates dropped, then by
// hash bucket of the final table, and in order of insertion within a
// bucket. cbioportal-core joins study groups in this order.
func javaHashSetOrder(items []string) []string {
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
	bucket := func(s string) int { return javaHashBucket(s, capacity) }
	sort.SliceStable(unique, func(i, j int) bool { return bucket(unique[i]) < bucket(unique[j]) })
	return unique
}

// javaHashBucket is the bucket of s in a Java HashMap or HashSet of the
// given capacity (a power of two). Java iterates a map by bucket, and in
// insertion order within one.
func javaHashBucket(s string, capacity int) int {
	h := uint32(javaStringHash(s))
	return int((h ^ h>>16) & uint32(capacity-1))
}

// javaHashSetIteration is the order Java iterates a HashSet (or HashMap)
// that the items were added to one by one, given each item's hashCode:
// by bucket of the final table (16 buckets, doubled past 3/4 full), and in
// insertion order within a bucket.
func javaHashSetIteration[T any](items []T, hash func(T) int32) []T {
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
