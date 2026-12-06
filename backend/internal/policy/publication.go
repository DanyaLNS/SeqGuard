package policy

import "time"

const PublicationState = "published"
const ReviewDelay = time.Second

// AllowPublication uses the age of the last successful read at the incoming event.
func AllowPublication(age time.Duration, hasRead bool) bool {
	return hasRead && age >= ReviewDelay
}
