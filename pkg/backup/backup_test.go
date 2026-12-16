package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCreateInspectAndRestorePreservesTargetPaths(t *testing.T) {
	source := t.TempDir()
	config := filepath.Join(source, "config.toml")
	require.NoError(t, os.WriteFile(config, []byte("[storage.local]\ndata_dir = '/source/data'\n[database]\ndir = '/source/db'\n[audiobooks]\ndir = '/source/books'\n[server]\nport = 8080\n[server.admin]\npassword = 'secret'\n[tokens]\nyoutube = 'key'\n"), 0600))
	covers := filepath.Join(source, "covers")
	require.NoError(t, os.MkdirAll(covers, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(covers, "cover.png"), []byte("image"), 0600))
	cookies := filepath.Join(source, "cookies.txt")
	require.NoError(t, os.WriteFile(cookies, []byte("cookie"), 0600))
	var archive bytes.Buffer
	manifest, err := Create(context.Background(), ExportOptions{ConfigPath: config, CoversDir: covers, CookiesPath: cookies, Version: "vtest", IncludeSecrets: true, ExportDatabase: func(w io.Writer) error { _, err := w.Write([]byte("badger")); return err }}, &archive)
	require.NoError(t, err)
	require.Equal(t, 1, manifest.Counts.CustomCovers)
	info, err := Inspect(bytes.NewReader(archive.Bytes()))
	require.NoError(t, err)
	require.Equal(t, "vtest", info.PodsyncVersion)
	target := t.TempDir()
	targetConfig := filepath.Join(target, "config.toml")
	require.NoError(t, os.WriteFile(targetConfig, []byte("[storage.local]\ndata_dir = '/target/data'\n[database]\ndir = '/target/db'\n[audiobooks]\ndir = '/target/books'\n[server]\nport = 9090\n"), 0600))
	var restored []byte
	result, err := Restore(context.Background(), bytes.NewReader(archive.Bytes()), RestoreOptions{ConfigPath: targetConfig, CoversDir: filepath.Join(target, "covers"), CookiesPath: filepath.Join(target, "cookies.txt"), PreserveStoragePaths: true, RestoreDatabase: true, RestoreCovers: true, RestoreCookies: true, RestoreDatabaseStream: func(r io.Reader) error { restored, _ = io.ReadAll(r); return nil }})
	require.NoError(t, err)
	require.True(t, result.DatabaseRestored)
	require.Equal(t, []byte("badger"), restored)
	got, err := os.ReadFile(targetConfig)
	require.NoError(t, err)
	require.Contains(t, string(got), "/target/data")
	require.Contains(t, string(got), "/target/db")
	require.Contains(t, string(got), "/target/books")
	require.Contains(t, string(got), "port = 9090")
	require.Equal(t, []byte("image"), mustRead(t, filepath.Join(target, "covers", "cover.png")))
	require.Equal(t, []byte("cookie"), mustRead(t, filepath.Join(target, "cookies.txt")))
}

func TestCreateWithoutSecrets(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config.toml")
	require.NoError(t, os.WriteFile(config, []byte("[tokens]\nyoutube='secret'\n[server.admin]\npassword='secret'\n[telegram]\nenabled=true\ntoken='bot-secret'\n[matrix]\nenabled=true\naccess_token='matrix-secret'\n"), 0600))
	var out bytes.Buffer
	_, err := Create(context.Background(), ExportOptions{ConfigPath: config, IncludeSecrets: false, ExportDatabase: func(w io.Writer) error { _, err := w.Write([]byte("db")); return err }}, &out)
	require.NoError(t, err)
	info, err := Inspect(bytes.NewReader(out.Bytes()))
	require.NoError(t, err)
	require.False(t, info.IncludesSecrets)
	extracted := t.TempDir()
	require.NoError(t, extract(bytes.NewReader(out.Bytes()), extracted))
	contents := string(mustRead(t, filepath.Join(extracted, "config.toml")))
	require.NotContains(t, contents, "bot-secret")
	require.NotContains(t, contents, "matrix-secret")
	require.Contains(t, contents, "[matrix]\n  enabled = false")
}

func TestRestorePreservesTargetMatrixCredentialsAndHomeserver(t *testing.T) {
	const incoming = "[matrix]\nhomeserver = 'https://remote.example'\naccess_token = 'incoming-secret'\n"
	const target = "[matrix]\nhomeserver = 'https://target.example'\naccess_token = 'target-secret'\n"
	for _, tc := range []struct{ preserveSecrets, preserveMatrix bool }{{true, false}, {false, true}} {
		got, err := mergeConfig([]byte(incoming), []byte(target), false, tc.preserveSecrets, tc.preserveMatrix)
		require.NoError(t, err)
		require.Contains(t, string(got), "https://target.example")
		require.Contains(t, string(got), "target-secret")
		require.NotContains(t, string(got), "https://remote.example")
		require.NotContains(t, string(got), "incoming-secret")
	}
	got, err := mergeConfig([]byte(incoming), []byte(target), false, false, false)
	require.NoError(t, err)
	require.Contains(t, string(got), "https://remote.example")
	require.Contains(t, string(got), "incoming-secret")
}

func TestRestoreRejectsUnexpectedArchiveEntries(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "source.toml")
	require.NoError(t, os.WriteFile(config, []byte("[server]\nport = 8080\n"), 0600))
	var original bytes.Buffer
	_, err := Create(context.Background(), ExportOptions{
		ConfigPath:     config,
		ExportDatabase: func(w io.Writer) error { _, err := w.Write([]byte("db")); return err },
	}, &original)
	require.NoError(t, err)

	tests := []struct {
		name   string
		header tar.Header
		data   []byte
	}{
		{"extra cover", tar.Header{Name: "covers/extra.png", Mode: 0600}, []byte("image")},
		{"duplicate name", tar.Header{Name: "config.toml", Mode: 0600}, []byte("replacement")},
		{"unsupported type", tar.Header{Name: "covers/link.png", Typeflag: tar.TypeSymlink, Linkname: "config.toml"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := appendArchiveEntry(t, original.Bytes(), tt.header, tt.data)
			_, err := Inspect(bytes.NewReader(archive))
			require.Error(t, err)

			target := t.TempDir()
			targetConfig := filepath.Join(target, "config.toml")
			require.NoError(t, os.WriteFile(targetConfig, []byte("original"), 0600))
			_, err = Restore(context.Background(), bytes.NewReader(archive), RestoreOptions{
				ConfigPath: targetConfig, CoversDir: filepath.Join(target, "covers"),
				RestoreCovers: true,
			})
			require.Error(t, err)
			require.Equal(t, []byte("original"), mustRead(t, targetConfig))
			_, statErr := os.Stat(filepath.Join(target, "covers", "extra.png"))
			require.True(t, os.IsNotExist(statErr))
		})
	}
}

func appendArchiveEntry(t *testing.T, original []byte, header tar.Header, data []byte) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(original))
	require.NoError(t, err)
	tr := tar.NewReader(gz)
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		require.NoError(t, tw.WriteHeader(h))
		_, err = io.Copy(tw, tr)
		require.NoError(t, err)
	}
	header.Size = int64(len(data))
	require.NoError(t, tw.WriteHeader(&header))
	_, err = tw.Write(data)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, zw.Close())
	require.NoError(t, gz.Close())
	return out.Bytes()
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return b
}
