package file_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	. "github.com/onsi/gomega"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/file"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/file/filefakes"
)

func TestWriteFiles(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	mgr := file.NewStdLibOSFileManager()
	tmpDir := t.TempDir()
	files := []file.File{
		{Type: file.TypeRegular, Path: filepath.Join(tmpDir, "regular-1.conf"), Content: []byte("regular-1")},
		{Type: file.TypeRegular, Path: filepath.Join(tmpDir, "regular-2.conf"), Content: []byte("regular-2")},
		{Type: file.TypeSecret, Path: filepath.Join(tmpDir, "secret.conf"), Content: []byte("secret")},
	}
	for _, f := range files {
		g.Expect(file.Write(mgr, f)).To(Succeed())
	}

	entries, err := os.ReadDir(tmpDir)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(entries).To(HaveLen(len(files)))

	for _, f := range files {
		info, err := os.Stat(f.Path)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(info.IsDir()).To(BeFalse())

		mode := os.FileMode(0o644)
		if f.Type == file.TypeSecret {
			mode = 0o640
		}
		g.Expect(info.Mode()).To(Equal(mode))

		content, err := os.ReadFile(f.Path)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(content).To(Equal(f.Content))
	}
}

func TestWriteFilesUnsupportedType(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	mgr := file.NewStdLibOSFileManager()
	g.Expect(func() {
		_ = file.Write(mgr, file.File{Type: 123, Path: "unsupported.conf"})
	}).To(Panic())
}

func TestWriteFilesIOErrors(t *testing.T) {
	t.Parallel()

	files := []file.File{
		{Type: file.TypeRegular, Path: "regular.conf", Content: []byte("regular")},
		{Type: file.TypeSecret, Path: "secret.conf", Content: []byte("secret")},
	}

	t.Run("returns a close error from the deferred close path", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		tmpFile, err := os.CreateTemp(t.TempDir(), "close-error-*.conf")
		g.Expect(err).ToNot(HaveOccurred())

		mgr := &filefakes.OSFileManagerMock{
			CreateFunc: func(_ string) (*os.File, error) {
				return tmpFile, nil
			},
			ChmodFunc: func(_ *os.File, _ os.FileMode) error {
				return nil
			},
			WriteFunc: func(file *os.File, _ []byte) error {
				return file.Close()
			},
		}

		err = file.Write(mgr, files[0])
		g.Expect(err).To(HaveOccurred())
		g.Expect(err.Error()).To(ContainSubstring("failed to close file"))
	})

	errTest := errors.New("test error")
	tests := []struct {
		name  string
		setup func(t *testing.T) *filefakes.OSFileManagerMock
	}{
		{
			name: "create",
			setup: func(_ *testing.T) *filefakes.OSFileManagerMock {
				return &filefakes.OSFileManagerMock{
					CreateFunc: func(_ string) (*os.File, error) {
						return nil, errTest
					},
				}
			},
		},
		{
			name: "chmod",
			setup: func(t *testing.T) *filefakes.OSFileManagerMock {
				t.Helper()
				return &filefakes.OSFileManagerMock{
					CreateFunc: func(_ string) (*os.File, error) {
						return os.CreateTemp(t.TempDir(), "chmod-error-*")
					},
					ChmodFunc: func(_ *os.File, _ os.FileMode) error {
						return errTest
					},
				}
			},
		},
		{
			name: "write",
			setup: func(t *testing.T) *filefakes.OSFileManagerMock {
				t.Helper()
				return &filefakes.OSFileManagerMock{
					CreateFunc: func(_ string) (*os.File, error) {
						return os.CreateTemp(t.TempDir(), "write-error-*")
					},
					ChmodFunc: func(_ *os.File, _ os.FileMode) error {
						return nil
					},
					WriteFunc: func(_ *os.File, _ []byte) error {
						return errTest
					},
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			mgr := tt.setup(t)
			for _, f := range files {
				err := file.Write(mgr, f)
				g.Expect(err).To(HaveOccurred())
				g.Expect(err).To(MatchError(errTest))
			}
		})
	}
}

func TestConvertAgentFile(t *testing.T) {
	t.Parallel()

	t.Run("converts agent files to internal files", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		agentFile := agent.File{
			Contents: []byte("file contents"),
			Meta: &pb.FileMeta{
				Name:        "regular-file",
				Permissions: file.RegularFileMode,
			},
		}
		expFile := file.File{
			Path:    "regular-file",
			Content: []byte("file contents"),
			Type:    file.TypeRegular,
		}

		secretAgentFile := agent.File{
			Contents: []byte("secret contents"),
			Meta: &pb.FileMeta{
				Name:        "secret-file",
				Permissions: file.SecretFileMode,
			},
		}
		expSecretFile := file.File{
			Path:    "secret-file",
			Content: []byte("secret contents"),
			Type:    file.TypeSecret,
		}

		convertedFile, err := file.Convert(agentFile)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(convertedFile).To(Equal(expFile))

		convertedSecretFile, err := file.Convert(secretAgentFile)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(convertedSecretFile).To(Equal(expSecretFile))
	})

	t.Run("rejects agent files with unsupported permissions", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		_, err := file.Convert(agent.File{
			Contents: []byte("file contents"),
			Meta: &pb.FileMeta{
				Name:        "invalid-file",
				Permissions: "0600",
			},
		})

		g.Expect(err).To(MatchError("unknown file permissions \"0600\""))
	})

	t.Run("rejects agent files without metadata", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		_, err := file.Convert(agent.File{})

		g.Expect(err).To(MatchError("agent file metadata is required"))
	})
}
