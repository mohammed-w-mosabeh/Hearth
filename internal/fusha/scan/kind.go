package scan

import (
	"path/filepath"
	"strings"
)

// Kind says what a folder or file is for.
type Kind uint8

// The kinds, in the order the snapshot stores them: append only.
const (
	Folder Kind = iota
	File
	Project
	Artifact
	Cache
	Git
	Media
	Archive
	App
	Trash
	Download
	Docker
	Packages
	Logs
	Flatpak
	VM
	Model
	Browser
	System
	Mount // another file system is mounted here; not entered
	numKinds
)

var kindNames = [numKinds]string{"folder", "file", "project", "artifact", "cache", "git", "media", "archive", "app", "trash",
	"download", "docker", "packages", "logs", "flatpak", "vm", "model", "browser", "system", "mount"}

func (k Kind) String() string {
	if k < numKinds {
		return kindNames[k]
	}
	return "folder"
}

// closed kinds cover everything below them: a package.json in a cache or in
// node_modules makes no project.
func (k Kind) closed() bool {
	switch k {
	case Artifact, Cache, Git, Trash, Docker, Packages, Logs, Flatpak, VM, Model, Browser, System:
		return true
	}
	return false
}

// inherits says whether a plain folder in one of kind k is of kind k too.
func (k Kind) inherits() bool { return k.closed() || k == App || k == Media }

var homeKinds = map[string]Kind{
	".cache": Cache, ".config": App, ".local/share": App, ".local/state": App, ".mozilla": App, ".thunderbird": App,
	".local/share/Trash": Trash, ".local/share/flatpak": Flatpak, ".var/app": Flatpak, "snap": Flatpak,
	".local/share/docker": Docker, ".local/share/containers": Docker,
	".ollama": Model, ".lmstudio": Model, ".cache/huggingface": Model, ".cache/lm-studio": Model,
	".cache/mozilla": Browser, ".cache/chromium": Browser, ".cache/google-chrome": Browser, ".cache/BraveSoftware": Browser,
	".cache/microsoft-edge": Browser, ".cache/vivaldi": Browser,
	".local/share/libvirt": VM, ".local/share/gnome-boxes": VM, "VirtualBox VMs": VM,
	"Downloads": Download, "Pictures": Media, "Music": Media, "Videos": Media,
}

var systemKinds = map[string]Kind{
	"/var/lib/docker": Docker, "/var/lib/containerd": Docker, "/var/lib/containers": Docker,
	"/var/cache/apt": Packages, "/var/lib/apt": Packages, "/var/lib/dpkg": Packages, "/var/log": Logs, "/var/cache": Cache,
	"/var/lib/flatpak": Flatpak, "/var/lib/snapd": Flatpak, "/snap": Flatpak, "/var/lib/libvirt/images": VM,
	"/var/lib/systemd/coredump": Logs, "/usr": System, "/boot": System, "/etc": System, "/opt": App, "/var/lib": App,
}

// Kinds are the folders known by their path: in home, and on the system.
func Kinds(home string) map[string]Kind {
	out := make(map[string]Kind, len(homeKinds)+len(systemKinds))
	for p, k := range systemKinds {
		out[p] = k
	}
	for p, k := range homeKinds {
		out[filepath.Join(home, p)] = k
	}
	return out
}

var extKinds = map[string]Kind{
	".mp4": Media, ".mkv": Media, ".mov": Media, ".avi": Media, ".webm": Media, ".mp3": Media, ".flac": Media, ".wav": Media,
	".ogg": Media, ".m4a": Media, ".jpg": Media, ".jpeg": Media, ".png": Media, ".heic": Media, ".tif": Media, ".tiff": Media,
	".cr2": Media, ".nef": Media, ".arw": Media, ".dng": Media, ".psd": Media,
	".zip": Archive, ".tar": Archive, ".gz": Archive, ".tgz": Archive, ".xz": Archive, ".zst": Archive, ".bz2": Archive,
	".7z": Archive, ".rar": Archive, ".iso": Archive, ".img": Archive, ".deb": Archive, ".appimage": Archive, ".run": Archive,
	".qcow2": VM, ".vdi": VM, ".vmdk": VM, ".vhdx": VM,
	".gguf": Model, ".safetensors": Model, ".ckpt": Model, ".onnx": Model,
	".log": Logs,
}

// fileKind is a file's kind: its folder's if that covers everything below,
// else by its extension.
func fileKind(parent Kind, name string) Kind {
	if parent.closed() {
		return parent
	}
	if k, ok := extKinds[strings.ToLower(filepath.Ext(name))]; ok {
		return k
	}
	return File
}
