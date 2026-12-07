package core

// CaseKey is a map key for an id that is only unique within its study, such
// as a sample, a patient or a clinical attribute.
func CaseKey(studyID, id string) string { return studyID + "\x00" + id }
