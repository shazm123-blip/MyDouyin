//go:build !android

package tvbox

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"os"
)

func engineJavaMatches(bin, name, goos, goarch string) bool {
	if goos == "windows" {
		if fi, err := os.Stat(bin); err != nil || fi.IsDir() {
			return false
		}
	} else if !isExecutable(bin) {
		return false
	}
	switch goos {
	case "darwin":
		if name != "java" {
			return false
		}
		cpu := macho.CpuArm64
		if goarch == "amd64" {
			cpu = macho.CpuAmd64
		}
		if f, err := macho.Open(bin); err == nil {
			defer f.Close()
			return f.Cpu == cpu
		}
		if f, err := macho.OpenFat(bin); err == nil {
			defer f.Close()
			for _, arch := range f.Arches {
				if arch.Cpu == cpu {
					return true
				}
			}
		}
		return false
	case "windows":
		if name != "java.exe" {
			return false
		}
		f, err := pe.Open(bin)
		if err != nil {
			return false
		}
		defer f.Close()
		return (goarch == "amd64" && f.Machine == pe.IMAGE_FILE_MACHINE_AMD64) ||
			(goarch == "arm64" && (f.Machine == pe.IMAGE_FILE_MACHINE_ARM64 || f.Machine == pe.IMAGE_FILE_MACHINE_AMD64))
	case "linux":
		if name != "java" {
			return false
		}
		f, err := elf.Open(bin)
		if err != nil {
			return false
		}
		defer f.Close()
		switch goarch {
		case "amd64":
			return f.Machine == elf.EM_X86_64
		case "arm64":
			return f.Machine == elf.EM_AARCH64
		default:
			return true
		}
	default:
		return name == "java"
	}
}
