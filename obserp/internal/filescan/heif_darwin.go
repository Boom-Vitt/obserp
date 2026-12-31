//go:build darwin && cgo && !ios

package filescan

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework CoreGraphics -framework ImageIO
#import <Foundation/Foundation.h>
#import <ImageIO/ImageIO.h>

// Runs only in a short-lived decoder process. No URLs or metadata cross the pipe.
static int renderStill(void *data, size_t len, int edge, long long pixels, int thumb) {
    @autoreleasepool {
        NSArray *types = @[@"public.heic", @"public.heif", @"public.avif"];
#if __MAC_OS_X_VERSION_MAX_ALLOWED >= 140200
        if (@available(macOS 14.2, *)) {
            if (CGImageSourceSetAllowableTypes((CFArrayRef)types) != 0) return 1;
        }
#endif
        NSData *input = [NSData dataWithBytesNoCopy:data length:len freeWhenDone:NO];
        CGImageSourceRef source = CGImageSourceCreateWithData((CFDataRef)input, NULL);
        if (!source || ![types containsObject:(NSString *)CGImageSourceGetType(source)] ||
            CGImageSourceGetCount(source) != 1) return 1;
        NSDictionary *info = (NSDictionary *)CGImageSourceCopyPropertiesAtIndex(source, 0, NULL);
        long long w = [[info objectForKey:(id)kCGImagePropertyPixelWidth] longLongValue];
        long long h = [[info objectForKey:(id)kCGImagePropertyPixelHeight] longLongValue];
        if (w <= 0 || h <= 0) return 1;
        if (w > edge || h > edge || w*h > pixels) return 2;
        NSDictionary *options = @{
            (id)kCGImageSourceCreateThumbnailFromImageAlways: @YES,
            (id)kCGImageSourceCreateThumbnailWithTransform: @YES,
            (id)kCGImageSourceThumbnailMaxPixelSize: @(thumb)
        };
        CGImageRef image = CGImageSourceCreateThumbnailAtIndex(source, 0, (CFDictionaryRef)options);
        if (!image || CGImageSourceGetStatusAtIndex(source, 0) != kCGImageStatusComplete) return 1;
        size_t width = CGImageGetWidth(image), height = CGImageGetHeight(image);
        if (!width || width > thumb || !height || height > thumb) return 1;
        CGColorSpaceRef rgb = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
        if (!rgb) return 1;
        CGContextRef ctx = CGBitmapContextCreate(NULL, width, height, 8, width * 4, rgb,
                            kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
        if (!ctx) return 1;
        CGRect rect = CGRectMake(0, 0, width, height);
        // ImageIO can report a complete image even if lazy decoding draws nothing.
        // Require visible pixels before adding paper behind transparent areas.
        CGContextClearRect(ctx, rect);
        CGContextDrawImage(ctx, rect, image);
        const uint8_t *rgba = CGBitmapContextGetData(ctx);
        if (!rgba) return 1;
        size_t alpha = 3, size = width * height * 4;
        while (alpha < size && rgba[alpha] == 0) alpha += 4;
        if (alpha >= size) return 1;
        CGContextSetBlendMode(ctx, kCGBlendModeDestinationOver);
        CGContextSetRGBFillColor(ctx, 1, 1, 1, 1);
        CGContextFillRect(ctx, rect);
        uint32_t dims[] = {(uint32_t)width, (uint32_t)height};
        if (fwrite(dims, sizeof(dims), 1, stdout) != 1 ||
            fwrite(CGBitmapContextGetData(ctx), size, 1, stdout) != 1 ||
            fflush(stdout) != 0) return 1;
        return 0;
    }
}
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"io"
	"os"
	"time"
	"unsafe"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const heifDecoderArg = "--obserp-decode-still-stdin"

// Run the bundled decoder before daemon startup. A stuck or crashed native
// codec can be terminated without killing an upload or leaving a file on disk.
func init() {
	if len(os.Args) == 2 && os.Args[1] == heifDecoderArg {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, DefaultMaxBytes+1))
		if err != nil || int64(len(data)) > DefaultMaxBytes || sniffImageMagic(data) != "image/heif" || !stillHEIF(data) {
			os.Exit(1)
		}
		os.Exit(int(C.renderStill(unsafe.Pointer(&data[0]), C.size_t(len(data)), maxImageDimension, C.longlong(maxImagePixels), photoMaxEdge)))
	}
}

func decodeHEIF(ctx context.Context, raw []byte) (image.Image, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, ErrUnsupportedImage
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd, err := phiguard.Command(ctx, "", self, heifDecoderArg)
	if err != nil {
		return nil, ErrUnsupportedImage
	}
	cmd.Env = []string{}
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, ErrUnsupportedImage
	}
	var dims [2]uint32
	var img *image.RGBA
	if err = binary.Read(out, binary.NativeEndian, &dims); err == nil &&
		dims[0] > 0 && dims[1] > 0 && dims[0] <= photoMaxEdge && dims[1] <= photoMaxEdge {
		img = image.NewRGBA(image.Rect(0, 0, int(dims[0]), int(dims[1])))
		_, err = io.ReadFull(out, img.Pix)
	}
	out.Close()
	if waitErr := cmd.Wait(); waitErr != nil || img == nil || err != nil {
		if cmd.ProcessState.ExitCode() == 2 {
			return nil, ErrBlockedImageBomb
		}
		return nil, ErrUnsupportedImage
	}
	return img, nil
}
