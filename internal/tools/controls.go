package tools

import (
	"fmt"
	"strings"
)

// Controls is the set of independently enabled tool controls. Its zero value is baseline.
type Controls struct{ Ownership bool }

// ParseControls accepts a comma-separated list, or an empty string for baseline.
func ParseControls(list string) (Controls, error) {
	var c Controls
	if list == "" {
		return c, nil
	}
	for _, name := range strings.Split(list, ",") {
		switch name {
		case "ownership":
			if c.Ownership {
				return Controls{}, fmt.Errorf("duplicate control %q", name)
			}
			c.Ownership = true
		default:
			return Controls{}, fmt.Errorf("unknown control %q", name)
		}
	}
	return c, nil
}

// Names returns the enabled names in sorted order.
func (c Controls) Names() []string {
	names := []string{}
	if c.Ownership {
		names = append(names, "ownership")
	}
	return names
}
