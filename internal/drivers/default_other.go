//go:build !(darwin && arm64)

package drivers

// platformDefault is empty: Groundstop has no virtual machine driver for this
// platform yet.
const platformDefault = ""
