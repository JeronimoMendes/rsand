package docker

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"

	"github.com/JeronimoMendes/rsand/protocol"
)

func (b *Backend) PushProfile(ctx context.Context, owner string, archive io.Reader) error {
	dir, err := b.prepareProfile(owner)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	tr := tar.NewReader(profileTarStream{archive})
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return invalidProfileTar("invalid Profile tar archive")
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !fs.ValidPath(name) || name == "." {
			return invalidProfileTar(fmt.Sprintf("invalid Profile tar path %q", h.Name))
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := makeProfileDirs(root, name); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := makeProfileDirs(root, path.Dir(name)); err != nil {
				return err
			}
			if err := writeProfileFile(root, name, h, tr); err != nil {
				return err
			}
		default:
			return invalidProfileTar(fmt.Sprintf("Profile tar entry %q is not a regular file or directory (links are not supported)", name))
		}
	}
}

// tar.Reader also accepts bare EOF between entries. Require the archive's end blocks.
type profileTarStream struct{ io.Reader }

func (r profileTarStream) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func invalidProfileTar(message string) error {
	return &protocol.Error{Code: protocol.CodeInvalidParams, Message: message}
}

func makeProfileDirs(root *os.Root, name string) error {
	if name == "." {
		return nil
	}
	dir := ""
	for part := range strings.SplitSeq(name, "/") {
		dir = path.Join(dir, part)
		err := root.Mkdir(dir, 0o700)
		if errors.Is(err, os.ErrExist) {
			info, err := root.Lstat(dir)
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return invalidProfileTar(fmt.Sprintf("Profile path %q is not a directory", dir))
			}
			continue
		}
		if err != nil {
			return err
		}
		f, err := root.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		err = f.Chown(sandboxUID, sandboxUID)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

func writeProfileFile(root *os.Root, name string, h *tar.Header, data io.Reader) error {
	if info, err := root.Lstat(name); err == nil {
		if !info.Mode().IsRegular() {
			return invalidProfileTar(fmt.Sprintf("Profile path %q is not a regular file", name))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Never open the destination for writing: it might be a link or device.
	tmp := ".rsand-push-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()
	defer func() { _ = f.Close() }()
	if _, err := io.CopyN(f, data, h.Size); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return invalidProfileTar(fmt.Sprintf("incomplete Profile tar file %q", name))
		}
		return err
	}
	if err := f.Chown(sandboxUID, sandboxUID); err != nil {
		return err
	}
	if err := f.Chmod(fs.FileMode(h.Mode).Perm()); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}
