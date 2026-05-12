## Metadata Patcher

A simple tool to patch metadata of xapk files.

Usage
```
go run main.go -xapk <file.xapk>
```

Output as merged APK (base + ABI split libs)
```
go run main.go -xapk <file.xapk> -output apk
```

Output
```
./output/dist.xapk
./output/dist.apk  # when -output apk
```

Troubleshooting
 - `java.lang.OutOfMemoryError: Java heap space`
   - Increase the heap size by changing `javaOpts="-Xmx256M"` to `javaOpts="-Xmx1g"` in apktool wrapper `/usr/bin/apktool`.
