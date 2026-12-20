//go:build android

package tvbox

func engineJavaMatches(bin, name, _, _ string) bool {
	return isExecutable(bin) && name == "java"
}
