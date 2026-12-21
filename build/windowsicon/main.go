// Command windowsicon prepares the resources for both Windows architectures.
// Run "go generate ." in the plugin root before a local Windows build.
package main

import (
	"bytes"
	"image/png"
	"log"
	"os"

	"github.com/tc-hib/winres"
)

func main() {
	raw, err := os.ReadFile("build/appicon.png")
	if err != nil {
		log.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		log.Fatal(err)
	}
	icon, err := winres.NewIconFromResizedImage(img, []int{16, 20, 24, 32, 40, 48, 64, 128, 256})
	if err != nil {
		log.Fatal(err)
	}

	// Wails v2 sets the small window icon from group 3. The window class
	// loads IDI_APPLICATION from the same module for the taskbar / Alt+Tab.
	// Both groups can refer to the same set of image resources.
	const wailsIcon, classIcon = winres.ID(3), winres.ID(32512)
	var resources winres.ResourceSet
	if err := resources.SetIcon(wailsIcon, icon); err != nil {
		log.Fatal(err)
	}
	group := resources.Get(winres.RT_GROUP_ICON, wailsIcon, winres.LCIDNeutral)
	if err := resources.Set(winres.RT_GROUP_ICON, classIcon, winres.LCIDNeutral, group); err != nil {
		log.Fatal(err)
	}
	for _, arch := range []winres.Arch{winres.ArchAMD64, winres.ArchARM64} {
		var out bytes.Buffer
		if err := resources.WriteObject(&out, arch); err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile("appicon_windows_"+string(arch)+".syso", out.Bytes(), 0644); err != nil {
			log.Fatal(err)
		}
	}
}
