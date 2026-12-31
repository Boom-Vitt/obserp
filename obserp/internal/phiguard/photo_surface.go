package phiguard

import (
	"image"
	"math"
	"slices"
)

// OrdinaryPhotoSurface provides corroboration only after a private model review.
// A model can call a washed-out radiograph a blank page. Require a separate,
// positive pixel test: flat, unclipped lighting across a pale sheet, with
// only sparse, hard outlines for a solid object.
func OrdinaryPhotoSurface(img image.Image, kind string) bool {
	// The sample centres need room for a 5x5 neighbourhood at camera resolution.
	const n = paperSamples
	const centre = float64(n-1) / 2
	b := img.Bounds()
	if min(b.Dx(), b.Dy()) < n*8 {
		return false
	}
	smooth := true
	var light, pale, steps, soft, edges int
	var coloured, rim, middle, lower, high, ink, across, down int
	var crowded, continuous bool
	var marginSamples int
	var rg, bg int
	var colorEdge [n / 4][n / 4]bool
	var lettering [n / 8][n / 8]bool
	inkTiles := 0
	var detail, dark [n / 4][n / 4]int
	var prior [n]int
	var mean, xSlope, ySlope, squares float64
	var grid [n][n]float64
	for y := range n {
		left := 0
		for x := range n {
			px := b.Min.X + (2*x+1)*b.Dx()/(2*n)
			py := b.Min.Y + (2*y+1)*b.Dy()/(2*n)
			margin := false
			sum, peak, low := 0, 0, 255
			for j := py - 2; j <= py+2; j++ {
				for i := px - 2; i <= px+2; i++ {
					r, g, blue, a := img.At(i, j).RGBA()
					if a != 65535 {
						return false
					}
					if max(r, g, blue)-min(r, g, blue) > 24*257 {
						if kind == "document" && min(x, y, n-1-x, n-1-y) < n/10 && min(r, g, blue) >= 40*257 {
							// A single coloured surface along the outer edge is not printed ink.
							dr, db := int(r)-int(g), int(blue)-int(g)
							if marginSamples == 0 {
								rg, bg = dr, db
							}
							if max(dr-rg, rg-dr, db-bg, bg-db) > 36*257 {
								return false
							}
							marginSamples++
							margin = true
						} else if kind != "object" {
							return false
						}
						if min(x, y, n-1-x, n-1-y) < n/8 {
							rim++
						}
					}
					value := int(min(r, g, blue) >> 8)
					sum += value
					peak, low = max(peak, value), min(low, value)
				}
			}
			smooth = smooth && peak-low <= 2
			v := (sum + 12) / 25
			r, g, blue, _ := img.At(px, py).RGBA()
			if peak-low > 24 {
				edges++
				v = int(min(r, g, blue) >> 8)
			}
			// Count a saturated object silhouette without counting its JPEG fringe as ink.
			if max(r, g, blue)-min(r, g, blue) > 32*257 {
				coloured++
				colorEdge[y/4][x/4] = true
				v = 0
			}
			// A black viewer frame is not the outline of an object or printed ink.
			if v < 48 && min(x, y, n-1-x, n-1-y) == 0 && !colorEdge[y/4][x/4] {
				return false
			}
			if v < 72 && !margin {
				ink++
				if kind == "document" && peak-low > 24 && !lettering[y/8][x/8] {
					lettering[y/8][x/8] = true
					inkTiles++
				}
			} else if v < 144 {
				middle++
			}
			if v >= 48 && v < 116 {
				lower++
			}
			if v >= 116 && v < 132 {
				continuous = true
			}
			if v >= 132 && v < 144 {
				high++
			}
			if v >= 239 {
				light++
			}
			if v >= 215 {
				pale++
			}
			if v < 128 {
				dark[y/4][x/4]++
				if kind == "document" && dark[y/4][x/4] > 11 {
					crowded = true
				}
			}
			if x > 0 && y > 0 {
				if v-left > 5 || left-v > 5 {
					across++
				}
				if v-prior[x] > 5 || prior[x]-v > 5 {
					down++
				}
				delta := max(v, left, prior[x]) - min(v, left, prior[x])
				if delta > 5 {
					detail[y/4][x/4]++
					if kind != "document" && detail[y/4][x/4] > 9 && !colorEdge[y/4][x/4] {
						crowded = true
					}
					if delta > 32 {
						steps++
					} else {
						soft++
					}
				}
			}
			left, prior[x] = v, v
			z := float64(sum) / 25
			grid[y][x] = z
			if margin {
				grid[y][x] = -1
			}
			u, w := float64(x)-centre, float64(y)-centre
			mean += z
			xSlope += z * u
			ySlope += z * w
			squares += u * u
		}
	}
	if kind == "document" {
		// Dark ink on shaded paper has a gap between ink and paper tones.
		print := middle == 0 && ink > 0 && ink*5 < n*n && pale*6 >= n*n
		if marginSamples == 0 && (print || !crowded && pale*2 >= n*n) && steps*100 >= n*n && soft*100 <= n*n {
			return true
		}
		// Anti-aliased print under a shadow has intermediate shades. Require
		// sharp ink and a consistent paper background even under the text.
		if ink < n*n/200 || steps*100 < n*n || edges*8 > n*n {
			return false
		}
		if marginSamples == 0 && pale*10 >= n*n {
			return !crowded && shadedPrint(&grid, false)
		}
		return inkTiles >= 6 && (marginSamples == 0 || marginSamples >= n*25) && shadedPrint(&grid, true)
	}
	if kind == "object" {
		// A frame alone is not an object. Reject continuous gray detail across a silhouette.
		if pale*10 < n*n || steps*100 < n*n || steps*12 > n*n || edges*12 > n*n {
			return false
		}
		// A solid object on a shaded surface still leaves a gap between the two tones.
		if lower > 0 && high > 0 && (continuous || soft > 0) {
			return false
		}
		// A thin coloured ruler cannot corroborate an object.
		if rim > 0 && (middle > 0 || coloured*2 >= n*n || coloured*5 < n*n) {
			return false
		}
		// Smooth cylindrical shading varies along one axis only.
		curved := coloured == 0 && min(across, down) == 0 && edges == 0 && soft > n && steps > n
		return curved || !crowded && soft*200 <= n*n
	}
	if kind != "blank" || steps+edges > 0 || soft > 10 {
		return false
	}
	// Fit one lighting plane. Isolated patches matter even when the mean error is small.
	mean /= n * n
	xSlope /= squares
	ySlope /= squares
	span := (math.Abs(xSlope) + math.Abs(ySlope)) * n
	// For a single lighting gradient, require a light background and a flat cross-axis.
	cross := min(math.Abs(xSlope), math.Abs(ySlope)) * n
	// A darker single-axis shadow is credible only when every patch is smooth.
	if cross < 10 && (cross >= 2 || !smooth && (mean-span/2 < 150 || light*20 < n*n)) {
		return false
	}
	if light*20 < n*n && max(math.Abs(xSlope), math.Abs(ySlope))*n < 70 {
		return false
	}
	if span < 80 || mean-span/2 < 130 || mean+span/2 > 254 {
		return false
	}
	var variance float64
	for y, row := range grid {
		for x, value := range row {
			expected := mean + (float64(x)-centre)*xSlope + (float64(y)-centre)*ySlope
			residual := value - expected
			variance += residual * residual
			if math.Abs(residual) > 3.0 {
				return false
			}
		}
	}
	// A diagonal paper shadow can have sensor grain on both axes.
	// Keep the per-point residual bound and the tighter single-axis rule.
	return variance < n*n*0.38 || cross >= 10 && variance < n*n*0.85
}

const paperSamples = 80

// Estimate illumination independently of sparse ink. Each patch needs
// exposed paper. A dark or continuous-tone inset cannot be averaged away
// against the surrounding page.
func shadedPrint(grid *[paperSamples][paperSamples]float64, compensate bool) bool {
	const side = 8
	const tiles = paperSamples / side
	var paper [tiles][tiles]float64
	for y := range tiles {
		for x := range tiles {
			var samples [side * side]float64
			for i := range side {
				copy(samples[i*side:], grid[y*side+i][x*side:(x+1)*side])
			}
			slices.Sort(samples[:])
			values := samples[:]
			if compensate {
				// Discount only the coloured outer margin in the lighting estimate.
				for len(values) > 0 && values[0] < 0 {
					values = values[1:]
				}
				if len(values) < side*2 {
					if min(x, y, tiles-1-x, tiles-1-y) > 0 {
						return false
					}
					continue
				}
			}
			level := values[len(values)*5/8]
			if level < 96 || values[len(values)*2/5]+16 < level || values[len(values)-1] > level+12 {
				return false
			}
			// In dim light require exposed paper even in the darker third of each tile.
			if !compensate && level < 135 || compensate && values[len(values)/3] < level-24 {
				return false
			}
			paper[y][x] = level
		}
	}
	const last = tiles - 1
	base := paper[0][0]
	dx, dy := (paper[0][last]-base)/last, (paper[last][0]-base)/last
	if compensate {
		// Fit the illumination from interior patches so the table cannot set the exposure.
		const span = last - 2
		dx, dy = (paper[1][last-1]-paper[1][1])/span, (paper[last-1][1]-paper[1][1])/span
		base = paper[1][1] - dx - dy
	}
	for y, row := range paper {
		for x, v := range row {
			if v == 0 {
				continue
			}
			if math.Abs(v-(base+float64(x)*dx+float64(y)*dy)) > 5 {
				return false
			}
		}
	}
	return true
}
