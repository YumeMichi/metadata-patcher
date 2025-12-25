## Metadata Patcher

A simple tool to patch metadata of xapk files.

Usage
```
go run main.go [xapk file]
```

Output
```
./output/dist.xapk
```

Troubleshooting
 - `java.lang.OutOfMemoryError: Java heap space`
   - Increase the heap size by changing `javaOpts="-Xmx256M"` to `javaOpts="-Xmx1g"` in apktool wrapper `/usr/bin/apktool`.
