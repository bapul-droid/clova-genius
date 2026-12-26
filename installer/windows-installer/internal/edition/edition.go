// Package edition holds the product name and version that the installer shows
// and writes into its logs and backup metadata. Keeping them in one place means
// a version bump cannot leave half the UI claiming the previous release.
package edition

// Version is the firmware/installer release version.
const Version = "1.5.1-fola"

// Name is the display name used in the GUI, the logs and the backup metadata.
const Name = "Clova Genius v1.5.1 New Year Edition — Genius Voice Fola (" + Version + ")"
