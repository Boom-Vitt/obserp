package filescan

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"strings"
)

const (
	maxArchiveEntries           = 1000
	maxArchiveTotalUncomp int64 = 100 << 20 // 100 MiB
	maxArchiveRatio       int64 = 100       // 100:1 max compression ratio
	ratioThresholdBytes   int64 = 1 << 20   // apply ratio check to entries > 1 MiB
)

const (
	mimeDOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	mimeXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	mimePPTX = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
)

// scanArchive inspects ZIP & OOXML containers for Zip Slip, Zip Bombs, encryption,
// VBA/ActiveX macros, and hidden executables/malware. It returns the verified OOXML
// MIME type when the archive is a valid clean OOXML package, or "" for a generic ZIP.
func scanArchive(raw []byte, textOnly bool) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", fmt.Errorf("%w: unreadable zip archive", ErrBlockedArchiveBomb)
	}
	if len(zr.File) > maxArchiveEntries {
		return "", fmt.Errorf("%w: %d entries exceeds limit %d", ErrBlockedArchiveBomb, len(zr.File), maxArchiveEntries)
	}

	var (
		declaredTotal uint64
		actualTotal   int64
		hasContentXML bool
		hasWordDoc    bool
		hasExcelBook  bool
		hasPptPres    bool
		hasMedia      bool
	)

	for _, f := range zr.File {
		if err := checkZipEntryName(f.Name); err != nil {
			return "", err
		}
		if (f.Flags&0x0001) != 0 || (f.Flags&0x0040) != 0 || f.Method == 99 {
			return "", fmt.Errorf("%w: encrypted archive entry %q", ErrBlockedArchiveBomb, f.Name)
		}

		// Header-level bomb guard before opening stream.
		if f.UncompressedSize64 > uint64(maxArchiveTotalUncomp) {
			return "", fmt.Errorf("%w: entry %q exceeds total uncompressed limit", ErrBlockedArchiveBomb, f.Name)
		}
		declaredTotal += f.UncompressedSize64
		if declaredTotal > uint64(maxArchiveTotalUncomp) {
			return "", fmt.Errorf("%w: total uncompressed size exceeds %d bytes", ErrBlockedArchiveBomb, maxArchiveTotalUncomp)
		}
		if f.UncompressedSize64 > uint64(ratioThresholdBytes) {
			if f.CompressedSize64 == 0 || f.UncompressedSize64 > f.CompressedSize64*uint64(maxArchiveRatio) {
				return "", fmt.Errorf("%w: entry %q compression ratio exceeds %d:1", ErrBlockedArchiveBomb, f.Name, maxArchiveRatio)
			}
		}

		lower := strings.ToLower(f.Name)
		if err := checkOfficeMacroPath(lower); err != nil {
			return "", err
		}
		if f.FileInfo().IsDir() {
			continue
		}

		entryExt := strings.ToLower(path.Ext(lower))
		// Only XML and relationship parts are fully parsed by the document text screen.
		if (entryExt != ".xml" && entryExt != ".rels") || strings.Contains("/"+lower, "/media/") || strings.Contains("/"+lower, "/embeddings/") {
			hasMedia = true
		}
		if blockedExecutableExts[entryExt] {
			return "", fmt.Errorf("%w: executable entry %q inside archive", ErrBlockedExecutable, f.Name)
		}

		switch lower {
		case "[content_types].xml":
			hasContentXML = true
		case "word/document.xml":
			hasWordDoc = true
		case "xl/workbook.xml":
			hasExcelBook = true
		case "ppt/presentation.xml":
			hasPptPres = true
		}

		entryRead, isContentMacro, err := scanZipEntryStream(f, maxArchiveTotalUncomp-actualTotal, lower == "[content_types].xml")
		if err != nil {
			return "", err
		}
		if isContentMacro {
			return "", fmt.Errorf("%w: macro-enabled content type in [Content_Types].xml", ErrBlockedOfficeMacro)
		}
		actualTotal += entryRead
		if actualTotal > maxArchiveTotalUncomp {
			return "", fmt.Errorf("%w: decompressed total exceeds %d bytes", ErrBlockedArchiveBomb, maxArchiveTotalUncomp)
		}
	}

	if hasContentXML {
		if textOnly && hasMedia {
			return "", ErrOfficeMedia
		}
		switch {
		case hasWordDoc:
			return mimeDOCX, nil
		case hasExcelBook:
			return mimeXLSX, nil
		case hasPptPres:
			return mimePPTX, nil
		}
	}
	return "", nil
}

func checkZipEntryName(name string) error {
	if name == "" || strings.ContainsRune(name, 0) {
		return fmt.Errorf("%w: empty or NUL entry name", ErrBlockedArchiveBomb)
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || strings.Contains(name, `\`) {
		return fmt.Errorf("%w: absolute or backslash path %q", ErrBlockedArchiveBomb, name)
	}
	if len(name) >= 2 && isASCIIAlpha(name[0]) && name[1] == ':' {
		return fmt.Errorf("%w: drive-letter path %q", ErrBlockedArchiveBomb, name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return fmt.Errorf("%w: path traversal %q", ErrBlockedArchiveBomb, name)
		}
	}
	cleaned := path.Clean(name)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return fmt.Errorf("%w: path traversal %q", ErrBlockedArchiveBomb, name)
	}
	return nil
}

func checkOfficeMacroPath(lower string) error {
	base := path.Base(lower)
	if base == "vbaproject.bin" || base == "vbadata.xml" ||
		strings.Contains(lower, "/vbaproject") || strings.Contains(lower, "/vba/") || strings.HasPrefix(lower, "vba/") {
		return fmt.Errorf("%w: %s", ErrBlockedOfficeMacro, lower)
	}
	ext := path.Ext(base)
	if ext == ".vba" || ext == ".cls" || ext == ".bas" || ext == ".frm" {
		return fmt.Errorf("%w: %s", ErrBlockedOfficeMacro, lower)
	}
	if ext == ".bin" && (strings.Contains(lower, "activex/") || strings.Contains(lower, "oleobject") || strings.Contains(lower, "embeddings/")) {
		return fmt.Errorf("%w: embedded activeX/OLE binary %s", ErrBlockedOfficeMacro, lower)
	}
	return nil
}

// scanZipEntryStream streams an entry with constant memory to enforce actual decompression
// limits, sniff member magic bytes, detect EICAR, and check [Content_Types].xml for macros.
func scanZipEntryStream(f *zip.File, remainingBudget int64, checkContentTypes bool) (int64, bool, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, false, fmt.Errorf("%w: cannot open entry %q", ErrBlockedArchiveBomb, f.Name)
	}
	defer func() { _ = rc.Close() }()

	// Per-entry streaming cap prevents a spoofed header from expanding past the 100:1 ratio or total budget.
	entryCap := remainingBudget
	if f.CompressedSize64 > 0 && f.CompressedSize64 <= uint64(maxArchiveTotalUncomp/maxArchiveRatio) {
		ratioCap := max(ratioThresholdBytes, int64(f.CompressedSize64)*maxArchiveRatio)
		if ratioCap < entryCap {
			entryCap = ratioCap
		}
	}
	if entryCap < 0 {
		entryCap = 0
	}

	const chunkSize = 32 * 1024
	const overlap = 128
	buf := make([]byte, chunkSize)
	var (
		totalRead int64
		header    []byte
		tail      []byte
		ctBuf     bytes.Buffer
	)

	lr := io.LimitReader(rc, entryCap+1)
	for {
		n, readErr := lr.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			totalRead += int64(n)
			if totalRead > entryCap {
				return totalRead, false, fmt.Errorf("%w: entry %q exceeded decompression limit", ErrBlockedArchiveBomb, f.Name)
			}

			if len(header) < 4096 {
				need := min(4096-len(header), n)
				header = append(header, chunk[:need]...)
			}

			// Scan tail+chunk so EICAR split across chunk boundaries cannot evade detection.
			window := append(tail, chunk...)
			if hasEICAR(window) {
				return totalRead, false, fmt.Errorf("%w: EICAR inside archive entry %q", ErrBlockedMalwareSignature, f.Name)
			}
			if len(window) > overlap {
				tail = append(tail[:0], window[len(window)-overlap:]...)
			} else {
				tail = append(tail[:0], window...)
			}

			if checkContentTypes && ctBuf.Len() < 1<<20 {
				ctBuf.Write(chunk[:min(n, (1<<20)-ctBuf.Len())])
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return totalRead, false, fmt.Errorf("%w: corrupted entry %q", ErrBlockedArchiveBomb, f.Name)
		}
	}

	if totalRead > ratioThresholdBytes && (f.CompressedSize64 == 0 || totalRead > int64(f.CompressedSize64)*maxArchiveRatio) {
		return totalRead, false, fmt.Errorf("%w: entry %q actual ratio exceeds %d:1", ErrBlockedArchiveBomb, f.Name, maxArchiveRatio)
	}

	if reason, blocked := detectExecutableHeader(header); blocked {
		return totalRead, false, fmt.Errorf("%w: %s inside archive entry %q", ErrBlockedExecutable, reason, f.Name)
	}

	isMacroCT := false
	if checkContentTypes {
		ctLower := strings.ToLower(ctBuf.String())
		if strings.Contains(ctLower, "vbaproject") || strings.Contains(ctLower, "macroenabled") {
			isMacroCT = true
		}
	}
	return totalRead, isMacroCT, nil
}
