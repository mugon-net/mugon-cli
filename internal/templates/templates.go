package templates

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/mugon-net/cli/internal/model"
)

//go:embed all:project
var projectTemplatesFS embed.FS

//go:embed all:parentframe/out
var ParentframeFS embed.FS

// The platform's default character, baked by scripts/gen-default-character.sh. `mugon dev` hands these files
// to every dev player, whatever character code they chose.
//
//go:embed character/default.code character/default.glb character/default.webp
var defaultCharacterFS embed.FS

// DefaultCharacterCode is the character code every dev tab starts with.
func DefaultCharacterCode() string {
	code, err := defaultCharacterFS.ReadFile("character/default.code")
	if err != nil {
		panic(err)
	}
	return strings.TrimSpace(string(code))
}

// Names of the default character's files, served by `mugon dev` under /character/.
const (
	DefaultCharacterModelFile   = "default.glb"
	DefaultCharacterMugshotFile = "default.webp"
)

// DefaultCharacterFile returns the contents of one of the default character's baked files.
func DefaultCharacterFile(name string) ([]byte, bool) {
	if name != DefaultCharacterModelFile && name != DefaultCharacterMugshotFile {
		return nil, false
	}
	content, err := defaultCharacterFS.ReadFile("character/" + name)
	return content, err == nil
}

func ParentframeFileSystem(projectConfig model.ProjectConfig, mainFramePort int, gameFramePort int, webrtcPort int, characterFilesPort int) (http.FileSystem, error) {
	parentframeSubFS, err := fs.Sub(ParentframeFS, "parentframe/out")
	if err != nil {
		return nil, err
	}
	settings, err := model.GetSettingDTOs(projectConfig.Settings)
	if err != nil {
		return nil, err
	}
	settingsJson, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	settingsValidWhenJson, err := marshalJson(strings.TrimSpace(projectConfig.SettingsValidWhen))
	if err != nil {
		return nil, err
	}
	data := map[string]string{
		"SettingsJson":           string(settingsJson),
		"SettingsValidWhenJson":  settingsValidWhenJson,
		"ProjectId":              projectConfig.Id,
		"JsSdkVersion":           projectConfig.JsSdkVersion,
		"DistributionDir":        projectConfig.DistributionDir,
		"DefaultDistributionDir": model.DefaultDistributionDir,
		"SourceDir":              projectConfig.SourceDir,
		"DefaultSourceDir":       model.DefaultSourceDir,
		"MainFramePort":          fmt.Sprint(mainFramePort),
		"GameFramePort":          fmt.Sprint(gameFramePort),
		"WebrtcPort":             fmt.Sprint(webrtcPort),
		"CharacterFilesPort":     fmt.Sprint(characterFilesPort),
		"DefaultCharacterCode":   DefaultCharacterCode(),
	}
	return NewTemplateFS(parentframeSubFS, data), nil
}

func NewTemplateFS(fsys fs.FS, data map[string]string) http.FileSystem {
	return &templateFileSystem{fsys: fsys, data: data}
}

type templateFileSystem struct {
	fsys fs.FS
	data map[string]string
}

func (t *templateFileSystem) Open(name string) (http.File, error) {
	clean := strings.TrimPrefix(name, "/")
	if clean == "" {
		clean = "."
	}

	info, err := fs.Stat(t.fsys, clean)
	if err != nil {
		return nil, err
	}

	if info.IsDir() {
		return http.FS(t.fsys).Open(name)
	}

	raw, err := fs.ReadFile(t.fsys, clean)
	if err != nil {
		return nil, err
	}

	tmpl, err := template.New(name).Parse(string(raw))
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, t.data); err != nil {
		return nil, err
	}

	processed := buf.Bytes()
	return &memFile{
		Reader: bytes.NewReader(processed),
		info:   memFileInfo{name: info.Name(), size: int64(len(processed))},
	}, nil
}

type memFile struct {
	*bytes.Reader
	info memFileInfo
}

func (m *memFile) Close() error                       { return nil }
func (m *memFile) Readdir(int) ([]fs.FileInfo, error) { return nil, nil }
func (m *memFile) Stat() (fs.FileInfo, error)         { return m.info, nil }

type memFileInfo struct {
	name string
	size int64
}

func (i memFileInfo) Name() string       { return i.name }
func (i memFileInfo) Size() int64        { return i.size }
func (i memFileInfo) Mode() fs.FileMode  { return 0444 }
func (i memFileInfo) ModTime() time.Time { return time.Time{} }
func (i memFileInfo) IsDir() bool        { return false }
func (i memFileInfo) Sys() any           { return nil }

// renderPath expands template actions in a template's relative path, so that e.g. a
// `{{.DistributionDir}}` directory lands where the project's config says it should.
func renderPath(path string, data map[string]string) (string, error) {
	if !strings.Contains(path, "{{") {
		return path, nil
	}
	tmpl, err := template.New(path).Parse(path)
	if err != nil {
		return "", err
	}
	var rendered strings.Builder
	if err := tmpl.Execute(&rendered, data); err != nil {
		return "", err
	}
	return rendered.String(), nil
}

func InstantiateProjectTemplate(
	id string,
	jsSdkVersion string,
	distributionDir string,
	sourceDir string,
	templateType model.TemplateEnum,
) error {
	data := map[string]string{
		"ProjectId":    id,
		"JsSdkVersion": jsSdkVersion,

		"DistributionDir":        distributionDir,
		"DefaultDistributionDir": model.DefaultDistributionDir,

		"SourceDir":        sourceDir,
		"DefaultSourceDir": model.DefaultSourceDir,

		"TemplateType": string(templateType),
	}

	folderPath := fmt.Sprintf("project/%s", string(templateType))
	return fs.WalkDir(projectTemplatesFS, folderPath, func(path string, dirEntry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if path == "" {
			return nil
		}

		relPath, err := filepath.Rel(folderPath, path)
		if err != nil {
			return err
		}

		targetPath, err := renderPath(strings.Replace(relPath, ".template", "", 1), data)
		if err != nil {
			return fmt.Errorf("failed to render template path %s: %w", relPath, err)
		}

		if dirEntry.IsDir() {
			if err := os.MkdirAll(targetPath, 0755); err != nil {
				return fmt.Errorf("failed to create directory %s: %w", targetPath, err)
			}
		} else {
			content, err := projectTemplatesFS.ReadFile(path)
			if err != nil {
				return fmt.Errorf("failed to read template file %s: %w", path, err)
			}

			processedContent := content
			if strings.HasSuffix(path, ".template") {
				tmpl, err := template.New(targetPath).Parse(string(content))
				if err == nil {
					var buf strings.Builder
					if err := tmpl.Execute(&buf, data); err == nil {
						re := regexp.MustCompile(`\n{3,}`)
						processedContent = []byte(re.ReplaceAllString(strings.ReplaceAll(buf.String(), "\r\n", "\n"), "\n\n"))
					}
				}
			}

			if err := os.WriteFile(targetPath, processedContent, 0644); err != nil {
				return fmt.Errorf("failed to write file %s: %w", targetPath, err)
			}
		}

		return nil
	})
}

// marshalJson renders a value for injection into the dev parentframe's inline
// script, where an empty expression must become `null` rather than `""`.
func marshalJson(value string) (string, error) {
	if value == "" {
		return "null", nil
	}
	encoded, err := json.Marshal(value)
	return string(encoded), err
}
