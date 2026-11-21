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
// file lies beneath another file and no directory is also a file. The
// inventory is a trie keyed by lowercased component, so retained memory is
// linear in the total path bytes: no per-path prefix set is built.
func ValidateInventory(files, dirs []string) error {
	root := &inventoryNode{dir: true, children: map[string]*inventoryNode{}}
	for _, f := range files {
		if err := root.add(f, false); err != nil {
			return err
		}
	}
	for _, d := range dirs {
		if err := root.add(d, true); err != nil {
			return err
		}
	}
	return nil
}

// inventoryNode is one path component of the inventory trie. spelling is the
// full prefix as first seen (a substring of that path, never a copy); the
// children map is keyed by the lowercased component.
type inventoryNode struct {
	spelling string
	dir      bool
	explicit bool
	children map[string]*inventoryNode
}

func (n *inventoryNode) add(p string, dir bool) error {
	if err := ValidateRelativePath(p); err != nil {
		return err
	}
	cur := n
	start := 0
	for start <= len(p) {
		end := strings.IndexByte(p[start:], '/')
		last := end < 0
		if last {
			end = len(p)
		} else {
			end += start
		}
		prefix := p[:end]
		isDir := !last || dir
		key := strings.ToLower(p[start:end])
		child, seen := cur.children[key]
		switch {
		case !seen:
			child = &inventoryNode{spelling: prefix, dir: isDir, explicit: last, children: map[string]*inventoryNode{}}
			cur.children[key] = child
		case child.spelling != prefix:
			return fmt.Errorf("paths %q and %q collide on case-insensitive filesystems", child.spelling, prefix)
		case !child.dir && isDir:
			return fmt.Errorf("path %q lies beneath file %q", p, prefix)
		case child.dir && !isDir:
			return fmt.Errorf("file %q is also a directory", prefix)
		case last && child.explicit:
			return fmt.Errorf("duplicate path %q", p)
		case last:
			child.explicit = true
		}
		cur = child
		start = end + 1
	}
	return nil
}
