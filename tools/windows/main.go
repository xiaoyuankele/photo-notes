// Build the Windows application resources before linking the desktop executable.
package main

import (
	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
	"image"
	"image/color"
	"log"
	"math"
	"os"
)

// Draw the Lucide Aperture pictogram on the project's sunlit orange square at icon resolution.
// Lucide and Feather licence texts are included with the desktop distribution.
func aperture() image.Image {
	const n = 512
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for x := 0; x < n; x++ {
		for y := 0; y < n; y++ {
			dx, dy := (float64(x)+.5)/n*28-14, (float64(y)+.5)/n*28-14
			if math.Hypot(math.Max(0, math.Abs(dx)-10), math.Max(0, math.Abs(dy)-10)) > 4 {
				continue
			}
			r := math.Hypot(dx, dy)
			ink := math.Abs(r-10) < .85
			for a := range 6 {
				sin, cos := math.Sincos(math.Pi / 3 * float64(a))
				u, v := dx*cos-dy*sin, dx*sin+dy*cos
				if u >= -2.32 && r <= 10 && math.Abs(v+4) < .78 {
					ink = true
				}
			}
			col := color.RGBA{0xe2, 0x72, 0x16, 255}
			if ink {
				col = color.RGBA{255, 255, 255, 255}
			}
			img.SetRGBA(x, y, col)
		}
	}
	return img
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func main() {
	var rs winres.ResourceSet
	icon, err := winres.NewIconFromResizedImage(aperture(), []int{256, 128, 64, 48, 32, 24, 16})
	check(err)
	check(rs.SetIcon(winres.ID(3), icon))
	rs.SetManifest(winres.AppManifest{Description: "摄影手记", DPIAwareness: winres.DPIPerMonitorV2, Compatibility: winres.Win10AndAbove, LongPathAware: true, UseCommonControlsV6: true})
	number := [4]uint16{0, 5, 1, 0}
	ver := version.Info{FileVersion: number, ProductVersion: number}
	for k, v := range map[string]string{version.ProductName: "摄影手记", version.FileDescription: "摄影手记 · 摄影资料与直出选片", version.FileVersion: "0.5.1", version.ProductVersion: "0.5.1", version.OriginalFilename: "摄影手记.exe"} {
		check(ver.Set(0x804, k, v))
	}
	rs.SetVersionInfo(ver)
	out, err := os.Create("rsrc_windows_amd64.syso")
	check(err)
	check(rs.WriteObject(out, winres.ArchAMD64))
	check(out.Close())
}
