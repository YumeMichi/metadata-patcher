package patcher

import (
	"archive/zip"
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
	"regexp"
	"strings"
)

var (
	outputDir = "output"
	ksPath    = "patcher/askey.keystore"
	ksPass    = "123456"
	xapkFile  = flag.String("xapk", "", "xapk file")
	outputFmt = flag.String("output", "apk", "output format: xapk or apk")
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

type SplitMergeStats struct {
	LibFiles    int
	AssetFiles  int
	UsedSplits  int
	SkippedApks int
}

func XapkPatcher() error {
	if *xapkFile == "" {
		if flag.NArg() == 0 {
			return errors.New("xapk file is required")
		}
		*xapkFile = flag.Arg(0)
	}
	*outputFmt = strings.ToLower(strings.TrimSpace(*outputFmt))
	if *outputFmt != "xapk" && *outputFmt != "apk" {
		return errors.New("output must be xapk or apk")
	}

	if err := isCommandAvailable("apktool", "zipalign", "apksigner"); err != nil {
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
	if err := extractZipToDir(xapkPath, workDir); err != nil {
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
	decodeArgs := []string{"d", "-f", apkSet.BaseApk, "-o", pkgDir}
	if *outputFmt != "apk" {
		decodeArgs = []string{"d", "-r", "-f", apkSet.BaseApk, "-o", pkgDir}
	}
	if err := runCmd("apktool", decodeArgs...); err != nil {
		return err
	}

	// 4. Patch global-metadata.dat
	if len(config.Conf.Patcher) == 0 {
		fmt.Println("Skip global-metadata.dat patch: config.patcher is empty")
	} else {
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
	}

	if *outputFmt == "apk" {
		if err := patchManifestForUniversalApk(filepath.Join(pkgDir, "AndroidManifest.xml")); err != nil {
			return err
		}

		stats, err := mergeSplitApkContents(pkgDir, apkSet.SplitApks)
		if err != nil {
			return err
		}
		fmt.Printf(
			"Merged %d native libraries and %d asset files from %d splits\n",
			stats.LibFiles,
			stats.AssetFiles,
			stats.UsedSplits,
		)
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

	if *outputFmt == "apk" {
		distApk := filepath.Join(workDir, "dist.apk")
		if err := moveFile(baseApk, distApk); err != nil {
			return err
		}
		fmt.Println("apk patched successfully")
		return nil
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
	packFiles := []string{
		"manifest.json",
		filepath.Base(baseApk),
	}
	if utils.PathExists(filepath.Join(workDir, "icon.png")) {
		packFiles = append(packFiles, "icon.png")
	}
	for _, s := range signedSplits {
		packFiles = append(packFiles, filepath.Base(s))
	}

	if err := createZipFromDir(filepath.Join(workDir, "dist.xapk"), workDir, packFiles); err != nil {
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

func mergeSplitApkContents(baseDir string, splitApks []string) (*SplitMergeStats, error) {
	stats := &SplitMergeStats{}

	for _, split := range splitApks {
		libCount, assetCount, err := mergeSelectedEntriesFromApk(baseDir, split)
		if err != nil {
			return nil, err
		}
		if libCount == 0 && assetCount == 0 {
			stats.SkippedApks++
			continue
		}

		stats.UsedSplits++
		stats.LibFiles += libCount
		stats.AssetFiles += assetCount
	}

	return stats, nil
}

func mergeSelectedEntriesFromApk(baseDir, splitPath string) (int, int, error) {
	reader, err := zip.OpenReader(splitPath)
	if err != nil {
		return 0, 0, fmt.Errorf("open split apk failed: %s: %w", splitPath, err)
	}
	defer reader.Close()

	libMerged := 0
	assetMerged := 0
	for _, file := range reader.File {
		entryPath := filepath.ToSlash(file.Name)
		if file.FileInfo().IsDir() {
			continue
		}

		switch {
		case strings.HasPrefix(entryPath, "lib/"):
			libMerged++
		case strings.HasPrefix(entryPath, "assets/"):
			assetMerged++
		default:
			continue
		}

		cleanPath := filepath.Clean(file.Name)
		targetPath := filepath.Join(baseDir, cleanPath)
		rel, err := filepath.Rel(baseDir, targetPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			return 0, 0, fmt.Errorf("invalid split entry: %s", file.Name)
		}

		if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
			return 0, 0, err
		}

		src, err := file.Open()
		if err != nil {
			return 0, 0, err
		}

		dst, err := os.Create(targetPath)
		if err != nil {
			src.Close()
			return 0, 0, err
		}

		if _, err := io.Copy(dst, src); err != nil {
			src.Close()
			dst.Close()
			return 0, 0, err
		}
		src.Close()
		dst.Close()
	}

	return libMerged, assetMerged, nil
}

func extractZipToDir(zipPath, targetDir string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer reader.Close()

	for _, file := range reader.File {
		cleanPath := filepath.Clean(file.Name)
		outPath := filepath.Join(targetDir, cleanPath)
		rel, err := filepath.Rel(targetDir, outPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("invalid zip entry: %s", file.Name)
		}

		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(outPath, 0755); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
			return err
		}

		in, err := file.Open()
		if err != nil {
			return err
		}

		out, err := os.Create(outPath)
		if err != nil {
			in.Close()
			return err
		}

		if _, err := io.Copy(out, in); err != nil {
			in.Close()
			out.Close()
			return err
		}
		in.Close()
		out.Close()
	}

	return nil
}

func createZipFromDir(outPath, baseDir string, files []string) error {
	output, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer output.Close()

	writer := zip.NewWriter(output)
	defer writer.Close()

	for _, relPath := range files {
		sourcePath := filepath.Join(baseDir, relPath)
		if err := addFileToZip(writer, sourcePath, filepath.ToSlash(relPath)); err != nil {
			return err
		}
	}
	return nil
}

func addFileToZip(writer *zip.Writer, filePath, entryName string) error {
	info, err := os.Stat(filePath)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return nil
	}

	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = entryName
	header.Method = zip.Deflate

	zipEntry, err := writer.CreateHeader(header)
	if err != nil {
		return err
	}

	in, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer in.Close()

	_, err = io.Copy(zipEntry, in)
	return err
}

func patchManifestForUniversalApk(manifestPath string) error {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}

	content := string(data)

	// Android App Bundle base APKs may mark split ABI as required.
	// Remove these flags so the merged universal APK can be installed directly.
	attrPatterns := []string{
		`\s+android:requiredSplitTypes="[^"]*"`,
		`\s+android:splitTypes="[^"]*"`,
	}
	for _, p := range attrPatterns {
		re := regexp.MustCompile(p)
		content = re.ReplaceAllString(content, "")
	}

	metaPatterns := []string{
		`(?s)\s*<meta-data[^>]*android:name="com\.android\.vending\.splits\.required"[^>]*/>`,
		`(?s)\s*<meta-data[^>]*android:name="com\.android\.vending\.splits"[^>]*/>`,
	}
	for _, p := range metaPatterns {
		re := regexp.MustCompile(p)
		content = re.ReplaceAllString(content, "")
	}

	return os.WriteFile(manifestPath, []byte(content), 0644)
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
