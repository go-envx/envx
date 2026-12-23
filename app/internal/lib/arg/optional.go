package arg

// Optional returns the positional argument at index i, or "" when i is out of range.
func Optional(args []string, i int) string {
	if i < 0 || i >= len(args) {
		return ""
	}
	return args[i]
}
