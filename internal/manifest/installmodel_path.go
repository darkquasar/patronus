package manifest

import (
	"errors"
	"fmt"
	"strings"
)

// This file holds the one portable-path rule shared by acquisition
// (provision.File), state (tree inventories) and command exports: a
// destination-relative, normalised path whose every component is legal on
// Linux, macOS and Windows, plus the inventory collision rules (duplicates,
// case-only duplicates, a file beneath a file, a directory that is also a
// file). Pure string checks; nothing touches the filesystem.

var windowsReservedNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// ValidateRelativePath checks one destination-relative path: no leading or
// trailing slash, no empty, dot or dot-dot component, and every component
// portable (no backslash, colon, Windows-unsafe punctuation or control
// characters, no trailing dot or space, no Windows-reserved device name).
// A basename such as "tool..old" is legal.
func ValidateRelativePath(p string) error {
	switch {
	case p == "":
		return errors.New("path is empty")
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q must be destination-relative", p)
	case strings.HasSuffix(p, "/"):
		return fmt.Errorf("path %q names a directory (trailing slash)", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if err := validatePathComponent(seg); err != nil {
			return fmt.Errorf("path %q: %w", p, err)
		}
	}
	return nil
}

func validatePathComponent(seg string) error {
	switch seg {
	case "":
		return errors.New("empty component")
	case ".", "..":
		return fmt.Errorf("component %q is not normalised", seg)
	}
	for _, r := range seg {
		switch {
		case r < 0x20 || r == 0x7f:
			return fmt.Errorf("component %q carries a control character", seg)
		case strings.ContainsRune(`\:<>"|?*`, r):
			return fmt.Errorf("component %q carries %q, which is not portable", seg, r)
		}
	}
	if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
		return fmt.Errorf("component %q ends with a dot or space, which Windows strips", seg)
	}
	base := strings.ToLower(seg)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	if windowsReservedNames[base] {
		return fmt.Errorf("component %q is a reserved device name on Windows", seg)
	}
	return nil
}

// ValidateInventory checks files and owned directories together: every path
// passes ValidateRelativePath, no path repeats (also case-insensitively), no
// file lies beneath another file and no directory is also a file.
func ValidateInventory(files, dirs []string) error {
	type node struct {
		spelling string
		dir      bool
		explicit bool
	}
	nodes := map[string]*node{}
	add := func(p string, dir bool) error {
		if err := ValidateRelativePath(p); err != nil {
			return err
		}
		parts := strings.Split(p, "/")
		for i := range parts {
			prefix := strings.Join(parts[:i+1], "/")
			key := strings.ToLower(prefix)
			last := i == len(parts)-1
			isDir := !last || dir
			n, seen := nodes[key]
			switch {
			case !seen:
				nodes[key] = &node{spelling: prefix, dir: isDir, explicit: last}
			case n.spelling != prefix:
				return fmt.Errorf("paths %q and %q collide on case-insensitive filesystems", n.spelling, prefix)
			case !n.dir && isDir:
				return fmt.Errorf("path %q lies beneath file %q", p, prefix)
			case n.dir && !isDir:
				return fmt.Errorf("file %q is also a directory", prefix)
			case last && n.explicit:
				return fmt.Errorf("duplicate path %q", p)
			case last:
				n.explicit = true
			}
		}
		return nil
	}
	for _, f := range files {
		if err := add(f, false); err != nil {
			return err
		}
	}
	for _, d := range dirs {
		if err := add(d, true); err != nil {
			return err
		}
	}
	return nil
}
