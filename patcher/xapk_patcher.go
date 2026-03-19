package patcher

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"metadata-patcher/config"
	"metadata-patcher/utils"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var (
	outputDir = "output"
	ksPath    = "patcher/askey.keystore"
	ksPass    = "123456"
	xapkFile  = flag.String("xapk", "", "xapk file")
)

type XapkManifest struct {
	PackageName string     `json:"package_name"`
	VersionName string     `json:"version_name"`
	SplitApks   []SplitApk `json:"split_apks"`
}

type SplitApk struct {
	File string `json:"file"`
	ID   string `json:"id"`
}

type ApkSet struct {
	BaseApk   string
	SplitApks []string
}

func XapkPatcher() error {
	if *xapkFile == "" {
		if len(os.Args) == 1 {
			return errors.New("xapk file is required")
		}
		*xapkFile = os.Args[1]
	}

	if err := isCommandAvailable("7z", "apktool", "zipalign", "apksigner"); err != nil {
		return err
	}

	appDir, err := os.Getwd()
	if err != nil {
		return err
	}

	workDir := filepath.Join(appDir, outputDir)
	if utils.PathExists(workDir) {
		if err := os.RemoveAll(workDir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(workDir, 0755); err != nil {
		return err
	}

	xapkPath, _ := filepath.Abs(*xapkFile)
	ksPath, _ = filepath.Abs(ksPath)

	// 1. Extract xapk
	if err := runCmd("7z", "x", "-y", xapkPath, "-o"+workDir); err != nil {
		return fmt.Errorf("extract xapk failed: %w", err)
	}

	// 2. Parse manifest.json
	manifestPath := filepath.Join(workDir, "manifest.json")
	manifest, err := LoadXapkManifest(manifestPath)
	if err != nil {
		return err
	}

	fmt.Println("Package:", manifest.PackageName)
	fmt.Println("Version:", manifest.VersionName)

	apkSet, err := ResolveApks(manifest, workDir)
	if err != nil {
		return err
	}
	baseApk := filepath.Join(workDir, filepath.Base(apkSet.BaseApk))

	// 3. Extract base apk
	pkgDir := filepath.Join(workDir, manifest.PackageName)
	if err := runCmd("apktool", "d", "-r", "-f", apkSet.BaseApk, "-o", pkgDir); err != nil {
		return err
	}

	// 4. Patch global-metadata.dat
	metaPath := filepath.Join(
		pkgDir,
		"assets/bin/Data/Managed/Metadata/global-metadata.dat",
	)
	tempMetaPath := filepath.Join(workDir, "global-metadata.dat")

	if !utils.PathExists(metaPath) {
		return errors.New("global-metadata.dat not found")
	}

	if err := MetadataPatcher(metaPath, tempMetaPath, config.Conf.Patcher); err != nil {
		return err
	}

	if err := moveFile(tempMetaPath, metaPath); err != nil {
		return err
	}

	// 5. Repack base apk
	if err := runCmd("apktool", "b", pkgDir); err != nil {
		return err
	}

	distApk := filepath.Join(pkgDir, "dist", filepath.Base(apkSet.BaseApk))
	alignedApk := filepath.Join(workDir, "aligned.apk")
	signedBase := filepath.Join(workDir, "base_signed.apk")

	if err := runCmd("zipalign", "-f", "4", distApk, alignedApk); err != nil {
		return err
	}

	if err := signApk(alignedApk, signedBase); err != nil {
		return err
	}

	if err := moveFile(signedBase, baseApk); err != nil {
		return err
	}

	// 6. Sign split apk
	var signedSplits []string
	for _, split := range apkSet.SplitApks {
		splitApk := filepath.Join(workDir, filepath.Base(split))
		signedSplit := filepath.Join(workDir,
			strings.TrimSuffix(filepath.Base(split), ".apk")+"_signed.apk",
		)
		if err := signApk(split, signedSplit); err != nil {
			return err
		}
		if err := moveFile(signedSplit, splitApk); err != nil {
			return err
		}
		signedSplits = append(signedSplits, splitApk)
	}

	// 7. Repack xapk
	args := []string{
		"a", "-tzip",
		filepath.Join(workDir, "dist.xapk"),
		"manifest.json",
		filepath.Base(baseApk),
	}

	if utils.PathExists("icon.png") {
		args = append(args, "icon.png")
	}

	for _, s := range signedSplits {
		args = append(args, filepath.Base(s))
	}

	cmd := exec.Command("7z", args...)
	cmd.Dir = workDir
	if config.Conf.Verbose {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}

	if err := cmd.Run(); err != nil {
		return err
	}

	fmt.Println("xapk patched successfully")
	return nil
}

func LoadXapkManifest(path string) (*XapkManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var m XapkManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}

	if m.PackageName == "" {
		return nil, errors.New("manifest.json missing package_name")
	}
	return &m, nil
}

func ResolveApks(m *XapkManifest, workDir string) (*ApkSet, error) {
	var base string
	var splits []string

	for _, s := range m.SplitApks {
		full := filepath.Join(workDir, s.File)
		if s.ID == "base" {
			base = full
		} else {
			splits = append(splits, full)
		}
	}

	if base == "" {
		return nil, errors.New("base apk not found")
	}

	return &ApkSet{
		BaseApk:   base,
		SplitApks: splits,
	}, nil
}

func signApk(inFile, outFile string) error {
	return runCmd(
		"apksigner", "sign",
		"--ks", ksPath,
		"--ks-key-alias", "askey",
		"--ks-pass", "pass:"+ksPass,
		"--key-pass", "pass:"+ksPass,
		"--out", outFile,
		inFile,
	)
}

func runCmd(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if config.Conf.Verbose {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}
	return cmd.Run()
}

func moveFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	return os.Remove(src)
}

func isCommandAvailable(cmds ...string) error {
	for _, c := range cmds {
		if _, err := exec.LookPath(c); err != nil {
			return fmt.Errorf("command not found: %s", c)
		}
	}
	return nil
}
