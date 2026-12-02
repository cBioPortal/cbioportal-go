package validate

// CoreRef is the cbioportal-core commit whose validateData.py this
// validator matches. It is the same commit as CBIOPORTAL_CORE_REF in the
// Dockerfile, the validateData.py the image ships; a test checks the two
// agree. To raise it, see docs/validator.md.
const CoreRef = "61438ff5cea71f361ad938cafe4b5bb86d604180"

// Matches says which validateData.py this validator matches.
func Matches() string {
	return "matches cbioportal-core validateData.py at " + CoreRef[:7]
}
