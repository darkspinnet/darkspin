//go:build mage

package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/magefile/mage/sh"
)

// Each compiler/options combination owns its objects. GCC supplies the actual
// dependency list, including system headers; content hashes avoid rebuilding
// merely because generated headers were rewritten with identical contents.
type fangObjectBuild struct {
	source    string
	object    string
	compiler  string
	arguments []string
}

func compileNativeFang(compiler, directory string, arguments, sources []string) ([]string, error) {
	compilerPath, err := exec.LookPath(compiler)
	if err != nil {
		return nil, fmt.Errorf("compilerPath: %w", err)
	}
	compilerPayload, err := os.ReadFile(compilerPath)
	if err != nil {
		return nil, fmt.Errorf("compilerRead: %w", err)
	}
	version, err := exec.Command(compilerPath, "--version").Output()
	if err != nil {
		return nil, fmt.Errorf("compilerVersion: %w", err)
	}
	// Hosted runners reinstall toolchains with fresh timestamps. Identify the
	// compiler by its contents so restored objects survive an equivalent install.
	signature := fmt.Sprintf("%s\n%x\n%s\n%s", compilerPath, sha256.Sum256(compilerPayload), version, strings.Join(arguments, "\x00"))
	digest := sha256.Sum256([]byte(signature))
	objectDirectory := filepath.Join(directory, fmt.Sprintf("%x", digest))
	objects := make([]string, 0, len(sources))
	builds := make([]fangObjectBuild, 0, len(sources))
	dependencyHashes := make(map[string]string)
	for _, source := range sources {
		relativePath, pathErr := filepath.Rel(filepath.Join("app", "fang"), source)
		if pathErr != nil {
			return nil, fmt.Errorf("sourcePath: %w", pathErr)
		}
		object := filepath.Join(objectDirectory, relativePath+".o")
		objects = append(objects, object)
		if isFangObjectCurrent(object, dependencyHashes) {
			continue
		}
		err = os.MkdirAll(filepath.Dir(object), 0755)
		if err != nil {
			return nil, fmt.Errorf("objectDirectory: %w", err)
		}
		builds = append(builds, fangObjectBuild{source: source, object: object, compiler: compilerPath, arguments: arguments})
	}
	workerCount := min(runtime.NumCPU(), 4, len(builds))
	fmt.Printf("Fang: compiling %d of %d files (%d cached, %d workers).\n", len(builds), len(sources), len(sources)-len(builds), workerCount)
	jobs := make(chan fangObjectBuild, len(builds))
	results := make(chan error, len(builds))
	for _, build := range builds {
		jobs <- build
	}
	close(jobs)
	for index := 0; index < workerCount; index++ {
		go compileFangObjects(jobs, results)
	}
	var compileErr error
	for range builds {
		err = <-results
		if err != nil && compileErr == nil {
			compileErr = err
		}
	}
	if compileErr != nil {
		return nil, fmt.Errorf("objectCompile: %w", compileErr)
	}
	return objects, nil
}

func compileFangObjects(jobs <-chan fangObjectBuild, results chan<- error) {
	for build := range jobs {
		results <- build.compile()
	}
}

func (e fangObjectBuild) compile() error {
	fmt.Printf("Fang: compiling %s\n", filepath.ToSlash(e.source))
	// Invalidate the manifest first: an interrupted compiler must never leave an
	// old manifest certifying a partially replaced object on the next build.
	err := os.Remove(e.object + ".json")
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("manifestRemove: %w", err)
	}
	arguments := append([]string{}, e.arguments...)
	arguments = append(arguments, "-MD", "-MF", e.object+".d", "-MT", "fang", "-c", e.source, "-o", e.object)
	err = sh.RunV(e.compiler, arguments...)
	if err != nil {
		return fmt.Errorf("compile[%s]: %w", e.source, err)
	}
	payload, err := os.ReadFile(e.object + ".d")
	if err != nil {
		return fmt.Errorf("dependencyRead: %w", err)
	}
	dependencies := fangDependencyPaths(string(payload))
	if len(dependencies) == 0 {
		return fmt.Errorf("dependencyParse: no dependencies for %s", e.source)
	}
	hashes := make(map[string]string, len(dependencies))
	for _, dependency := range dependencies {
		contents, readErr := os.ReadFile(dependency)
		if readErr != nil {
			return fmt.Errorf("dependencyHash[%s]: %w", dependency, readErr)
		}
		hashes[dependency] = fmt.Sprintf("%x", sha256.Sum256(contents))
	}
	payload, err = json.Marshal(hashes)
	if err != nil {
		return fmt.Errorf("manifestMarshal: %w", err)
	}
	err = os.WriteFile(e.object+".json", payload, 0600)
	if err != nil {
		return fmt.Errorf("manifestWrite: %w", err)
	}
	return nil
}

func isFangObjectCurrent(object string, dependencyHashes map[string]string) bool {
	fi, err := os.Stat(object)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return false
	}
	payload, err := os.ReadFile(object + ".json")
	if err != nil {
		return false
	}
	var hashes map[string]string
	err = json.Unmarshal(payload, &hashes)
	if err != nil || len(hashes) == 0 {
		return false
	}
	for dependency, expectedHash := range hashes {
		actualHash, isHashed := dependencyHashes[dependency]
		if !isHashed {
			contents, readErr := os.ReadFile(dependency)
			if readErr != nil {
				return false
			}
			actualHash = fmt.Sprintf("%x", sha256.Sum256(contents))
			dependencyHashes[dependency] = actualHash
		}
		if actualHash != expectedHash {
			return false
		}
	}
	return true
}

// -MT fixes the target name so drive letters cannot be mistaken for the target
// separator. Decode Make continuations, escaped spaces and literal dollars.
func fangDependencyPaths(declaration string) []string {
	declaration = strings.ReplaceAll(declaration, "\\\r\n", " ")
	declaration = strings.ReplaceAll(declaration, "\\\n", " ")
	if !strings.HasPrefix(declaration, "fang:") {
		return nil
	}
	declaration = strings.TrimPrefix(declaration, "fang:")
	paths := []string{}
	var path strings.Builder
	for index := 0; index < len(declaration); index++ {
		character := declaration[index]
		if character == '\\' && index+1 < len(declaration) && strings.ContainsRune(" \t#\\:", rune(declaration[index+1])) {
			index++
			path.WriteByte(declaration[index])
			continue
		}
		if character == '$' && index+1 < len(declaration) && declaration[index+1] == '$' {
			index++
		}
		if character == ' ' || character == '\t' || character == '\r' || character == '\n' {
			if path.Len() > 0 {
				paths = append(paths, path.String())
				path.Reset()
			}
			continue
		}
		path.WriteByte(character)
	}
	if path.Len() > 0 {
		paths = append(paths, path.String())
	}
	return paths
}
