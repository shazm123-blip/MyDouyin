//go:build applecore || tvcore

package media

// TV sends the original tracks to Media3. Apple builds omit the MKV parser.
// The low-level registration path remains available to non-Apple remux tests.
func coreMKVProbe() mkvProbe { return nil }
