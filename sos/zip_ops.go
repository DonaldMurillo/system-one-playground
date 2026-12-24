package sos

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// createZipArchive packages one or more files or directories (resolved safely
// inside baseDir) into a ZIP archive at dstPath, returning the number of files written.
func createZipArchive(baseDir string, resolvedTargets []string, dstPath string) (int, error) {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return 0, err
	}
	outFile, err := os.Create(dstPath)
	if err != nil {
		return 0, err
	}
	zw := zip.NewWriter(outFile)

	count := 0
	seen := map[string]bool{}
	addFile := func(diskPath, archiveName string) error {
		archiveName = filepath.ToSlash(strings.TrimLeft(archiveName, "/"))
		if archiveName == "" || seen[archiveName] {
			return nil
		}
		seen[archiveName] = true
		info, err := os.Stat(diskPath)
		if err != nil {
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = archiveName
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := os.Open(diskPath)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := io.Copy(w, f); err != nil {
			return err
		}
		count++
		return nil
	}

	for _, target := range resolvedTargets {
		info, err := os.Stat(target)
		if err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			return 0, err
		}
		if !info.IsDir() {
			rel := filepath.Base(target)
			if baseDir != "" {
				if r, err := filepath.Rel(baseDir, target); err == nil && !strings.HasPrefix(r, "..") {
					rel = r
				}
			}
			if err := addFile(target, rel); err != nil {
				_ = zw.Close()
				_ = outFile.Close()
				return 0, err
			}
			continue
		}
		err = filepath.WalkDir(target, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			if filepath.Clean(p) == filepath.Clean(dstPath) {
				return nil
			}
			rel, err := filepath.Rel(target, p)
			if err != nil {
				return err
			}
			return addFile(p, rel)
		})
		if err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			return 0, err
		}
	}

	if err := zw.Close(); err != nil {
		_ = outFile.Close()
		return 0, err
	}
	if err := outFile.Close(); err != nil {
		return 0, err
	}
	return count, nil
}

// extractZipArchive safely unpacks srcPath into destDir with strict zip-slip
// traversal protection and returns a sorted list of extracted relative filenames.
func extractZipArchive(srcPath, destDir string) ([]any, error) {
	zr, err := zip.OpenReader(srcPath)
	if err != nil {
		return nil, fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absDest, 0o755); err != nil {
		return nil, err
	}

	var extracted []string
	for _, f := range zr.File {
		cleanName := filepath.Clean(f.Name)
		if cleanName == "." || strings.HasPrefix(cleanName, "..") || filepath.IsAbs(cleanName) {
			return nil, fmt.Errorf("unsafe zip entry path %q", f.Name)
		}
		targetPath := filepath.Join(absDest, cleanName)
		rel, err := filepath.Rel(absDest, targetPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("zip entry escapes target directory: %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return nil, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return nil, err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		out, err := os.Create(targetPath)
		if err != nil {
			_ = rc.Close()
			return nil, err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, 64<<20))
		closeErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		extracted = append(extracted, filepath.ToSlash(rel))
	}

	sort.Strings(extracted)
	res := make([]any, len(extracted))
	for i, s := range extracted {
		res[i] = s
	}
	return res, nil
}
