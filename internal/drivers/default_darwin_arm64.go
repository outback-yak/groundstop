//go:build darwin && arm64

package drivers

import "github.com/outback-yak/groundstop/internal/driver/gondolin"

// platformDefault is the virtual machine driver of macOS on Apple silicon.
const platformDefault = gondolin.Name
