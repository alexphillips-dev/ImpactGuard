package collector

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	// Unraid 7.4.1 WebGUI DockerClient.php, dockerManPaths and getUserTemplatePath.
	unraidDockerTemplateDir     = "/boot/config/plugins/dockerMan/templates-user"
	maxDockerTemplateFiles      = model.MaxDockerTemplateIssues - 1
	maxDockerTemplateDirEntries = 2048
	maxDockerTemplateBytes      = 4 << 20
	maxDockerTemplateFacts      = 4096
)

var (
	errDockerTemplateType     = errors.New("non-regular saved Docker template")
	errDockerTemplateTooLarge = errors.New("saved Docker template exceeds file size limit")
	errDockerTemplateBudget   = errors.New("saved Docker template exceeds remaining capture budget")
	errDockerTemplateChanged  = errors.New("saved Docker template changed during capture")
)

// CollectDockerTemplates reads local user templates independently of the
// daemon. Only a fresh Docker inventory is used to reconcile saved settings.
func CollectDockerTemplates(ctx context.Context, docker model.Graph) (model.Graph, error) {
	return collectDockerTemplatesAt(ctx, docker, unraidDockerTemplateDir)
}

func collectDockerTemplatesAt(ctx context.Context, docker model.Graph, directory string) (model.Graph, error) {
	if err := ctx.Err(); err != nil {
		return model.Graph{}, err
	}
	dir, missing, err := openDockerTemplateDirectory(directory)
	if err != nil || missing {
		return collectDockerTemplates(ctx, docker, nil, nil, err != nil)
	}
	defer dir.Close()
	entries, err := dir.ReadDir(maxDockerTemplateDirEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return collectDockerTemplates(ctx, docker, nil, nil, true)
	}
	if len(entries) > maxDockerTemplateDirEntries {
		issues := model.DockerTemplateIssues{dockerTemplateIssue("", model.DockerTemplateScanLimit)}
		return collectDockerTemplates(ctx, docker, nil, issues, false)
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	var templates []dockerTemplate
	var captureBytes, files, facts int
	var issues model.DockerTemplateIssues
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return model.Graph{}, err
		}
		if !strings.HasPrefix(e.Name(), "my-") || !strings.HasSuffix(e.Name(), ".xml") {
			continue
		}
		if files == maxDockerTemplateFiles || captureBytes >= maxDockerTemplateBytes {
			issues = append(issues, dockerTemplateIssue("", model.DockerTemplateScanLimit))
			break
		}
		files++
		if !e.Type().IsRegular() {
			issues = append(issues, dockerTemplateIssue(e.Name(), model.DockerTemplateEntryType))
			continue
		}
		raw, err := readDockerTemplateFile(dir, e.Name(), maxDockerTemplateBytes-captureBytes)
		captureBytes += len(raw)
		if err != nil {
			reason := model.DockerTemplateReadFailed
			switch {
			case errors.Is(err, errDockerTemplateType):
				reason = model.DockerTemplateEntryType
			case errors.Is(err, errDockerTemplateTooLarge):
				reason = model.DockerTemplateTooLarge
			case errors.Is(err, errDockerTemplateBudget):
				reason = model.DockerTemplateScanLimit
			case errors.Is(err, errDockerTemplateChanged):
				reason = model.DockerTemplateChanged
			}
			issues = append(issues, dockerTemplateIssue(e.Name(), reason))
			continue
		}
		template, err := parseDockerTemplate(raw)
		if err != nil {
			issues = append(issues, dockerTemplateIssue(e.Name(), model.DockerTemplateXMLInvalid))
			continue
		}
		count := len(template.binds) + len(template.networks)
		for _, portBindings := range template.ports {
			count += len(portBindings)
		}
		if facts+count > maxDockerTemplateFacts {
			issues = append(issues, dockerTemplateIssue("", model.DockerTemplateScanLimit))
			break
		}
		facts += count
		template.file = e.Name()
		templates = append(templates, template)
	}
	return collectDockerTemplates(ctx, docker, templates, issues, false)
}

func openDockerTemplateDirectory(name string) (*os.File, bool, error) {
	if !cleanHostPath(name) || name == "/" {
		return nil, false, syscall.EINVAL
	}
	const flags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW
	fd, err := syscall.Open("/", flags, 0)
	if err != nil {
		return nil, false, err
	}
	parts := strings.Split(strings.TrimPrefix(name, "/"), "/")
	for i, part := range parts {
		child, err := syscall.Openat(fd, part, flags, 0)
		syscall.Close(fd)
		if err != nil {
			if i == len(parts)-1 && errors.Is(err, syscall.ENOENT) {
				return nil, true, nil // Unraid creates this directory when needed.
			}
			return nil, false, err
		}
		fd = child
	}
	return os.NewFile(uintptr(fd), "docker-templates"), false, nil
}

func readDockerTemplateFile(dir *os.File, name string, remaining int) ([]byte, error) {
	// The directory descriptor pins the verified path even if it is renamed
	// during capture. O_NONBLOCK avoids waiting on a FIFO in a malformed tree.
	fd, err := syscall.Openat(int(dir.Fd()), name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "docker-template")
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errDockerTemplateType
	}
	if info.Size() > maxDockerTemplateSize {
		return nil, errDockerTemplateTooLarge
	}
	if info.Size() > int64(remaining) {
		return nil, errDockerTemplateBudget
	}
	sizeLimit := min(maxDockerTemplateSize, remaining)
	raw, err := io.ReadAll(io.LimitReader(f, int64(sizeLimit)+1))
	if err != nil {
		return raw, err
	}
	after, err := f.Stat()
	if err != nil || len(raw) > sizeLimit || int64(len(raw)) != info.Size() || after.Size() != info.Size() || after.ModTime() != info.ModTime() {
		return raw, errDockerTemplateChanged
	}
	return raw, nil
}
