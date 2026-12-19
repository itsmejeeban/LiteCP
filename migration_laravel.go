package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
)

var migrationLaravelAutoload = regexp.MustCompile(`['"]/?\.\./(?:([A-Za-z0-9][A-Za-z0-9_.-]*)/)?vendor/autoload\.php['"]`)
var migrationLaravelFlatBootstrap = regexp.MustCompile(`['"]/?\.\./bootstrap/app\.php['"]`)

// Older live captures may have index.php without its application directory.
// Catch this before changing the destination website or importing its database.
func validateCapturedLaravelApplication(public, private string) error {
	entry, err := secureOpenManaged(public, "index.php", os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer entry.Close()
	info, err := entry.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	const maxEntrypointSize = 128 << 10
	content, err := io.ReadAll(io.LimitReader(entry, maxEntrypointSize+1))
	if err != nil {
		return err
	}
	if len(content) > maxEntrypointSize {
		return nil
	}
	project, found := "", false
	flat := migrationLaravelFlatBootstrap.Match(content)
	hasBootstrap := bytes.Contains(content, []byte("bootstrap/app.php"))
	for _, match := range migrationLaravelAutoload.FindAllSubmatch(content, -1) {
		name := string(match[1])
		if (name == "" && !flat) || (name != "" && !hasBootstrap) {
			continue
		}
		if found && name != project {
			return errors.New("the Laravel entry point references multiple private application directories")
		}
		project, found = name, true
	}
	if !found {
		return nil
	}
	for _, name := range []string{"vendor/autoload.php", "bootstrap/app.php"} {
		relative := path.Join(project, name)
		file, err := secureOpenManaged(private, relative, os.O_RDONLY, 0)
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("the capture is missing Laravel application file %s. Capture the website again to include its application directory", relative)
		}
		if err != nil {
			return err
		}
		info, err := file.Stat()
		_ = file.Close()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("the captured Laravel application file %s must be a regular file", relative)
		}
	}
	return nil
}
