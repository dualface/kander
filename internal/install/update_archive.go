package install

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

const (
	maxUpdateChecksums = 1 << 20
	maxUpdateArchive   = 128 << 20
	maxUpdateBinary    = 128 << 20
)

func (u updater) downloadBinary(ctx context.Context, target string) ([]byte, error) {
	goos, arch := upgradeGOOS(), upgradeGOARCH()
	if (goos != "linux" && goos != "darwin" && goos != "windows") || (arch != "amd64" && arch != "arm64") {
		return nil, fmt.Errorf("%s/%s: %w", goos, arch, errors.ErrUnsupported)
	}
	asset := "kander-" + goos + "-" + arch
	if goos == "windows" {
		asset += ".zip"
	} else {
		asset += ".tar.gz"
	}
	base := "https://github.com/dualface/kander/releases/download/v" + target + "/"
	sums, err := fetchUpgradeFile(ctx, u.download, base+"checksums.txt", maxUpdateChecksums)
	if err != nil {
		return nil, err
	}
	digest, err := updateChecksum(sums, asset)
	if err != nil {
		return nil, err
	}
	archive, err := fetchUpgradeFile(ctx, u.download, base+asset, maxUpdateArchive)
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(archive) != digest {
		return nil, errors.New(config.Text("upgrade.checksum", asset))
	}
	if goos == "windows" {
		return extractUpdateZip(archive)
	}
	return extractUpdateTar(archive)
}

func updateChecksum(sums []byte, asset string) ([sha256.Size]byte, error) {
	var result [sha256.Size]byte
	invalid := errors.New(config.Text("upgrade.checksum", asset))
	found := false
	for line := range strings.SplitSeq(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != asset {
			continue
		}
		if found || len(fields[0]) != hex.EncodedLen(len(result)) {
			return result, invalid
		}
		if _, err := hex.Decode(result[:], []byte(fields[0])); err != nil {
			return result, invalid
		}
		found = true
	}
	if !found {
		return result, invalid
	}
	return result, nil
}

func invalidUpdateArchive() error { return errors.New(config.Text("upgrade.archive")) }

func extractUpdateZip(data []byte) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(z.File) != 1 {
		return nil, invalidUpdateArchive()
	}
	f := z.File[0]
	if f.Name != "kander.exe" || !f.Mode().IsRegular() || f.UncompressedSize64 > maxUpdateBinary {
		return nil, invalidUpdateArchive()
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return readUpdateBinary(r)
}

func extractUpdateTar(data []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	unpacked := &io.LimitedReader{R: gz, N: 2*maxUpdateBinary + (1 << 20)}
	tr := tar.NewReader(unpacked)
	var binary []byte
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if header.Name != "kander" {
			continue
		}
		if binary != nil || header.Typeflag != tar.TypeReg || header.Size > maxUpdateBinary {
			return nil, invalidUpdateArchive()
		}
		binary, err = readUpdateBinary(tr)
		if err != nil {
			return nil, err
		}
	}
	if _, err := io.Copy(io.Discard, unpacked); err != nil {
		return nil, err
	}
	if binary == nil || unpacked.N == 0 {
		return nil, invalidUpdateArchive()
	}
	return binary, nil
}

func readUpdateBinary(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxUpdateBinary+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxUpdateBinary {
		return nil, invalidUpdateArchive()
	}
	return data, nil
}
