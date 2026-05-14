# zarchive-go

Pure Go implementation of [ZArchive](https://github.com/Exzap/ZArchive) - a file archive format with random-access reads and zstd compression.

Originally created for Wii U game dumps (.wua files), ZArchive is a general-purpose archive format optimized for random access.

## Features

- Random-access reads within stored files
- zstd compression (64KiB blocks)
- Case-insensitive path lookup (Windows-1252 encoding)
- Big-endian format (platform independent)
- SHA256 integrity verification
- Scales to multiple terabytes with millions of files

## Installation

```bash
go get github.com/Xpl0itU/zarchive-go
```

## Usage

### Writing Archives

```go
package main

import (
    "os"
    zarchive "github.com/Xpl0itU/zarchive-go"
)

func main() {
    f, _ := os.Create("archive.zar")
    defer f.Close()

    writer, _ := zarchive.NewSimpleWriter(f)
    defer writer.Close()

    writer.MakeDir("documents", false)
    writer.StartNewFile("documents/readme.txt")
    writer.AppendData([]byte("Hello, ZArchive!"))

    writer.MakeDir("data/nested", true)
    writer.StartNewFile("data/nested/file.txt")
    writer.AppendData([]byte("Nested content"))

    writer.Finalize()
}
```

### Reading Archives

```go
package main

import (
    "fmt"
    zarchive "github.com/Xpl0itU/zarchive-go"
)

func main() {
    reader, _ := zarchive.OpenFromFile("archive.zar")
    defer reader.Close()

    fileHandle := reader.LookUp("documents/readme.txt", true, false)
    if fileHandle != zarchive.InvalidNode {
        size := reader.GetFileSize(fileHandle)
        buf := make([]byte, size)
        n, _ := reader.ReadFromFile(fileHandle, 0, size, buf)
        fmt.Printf("Content: %s\n", buf[:n])
    }
}
```

## Wii U Archives (.wua)

ZArchive was originally designed for Wii U game dumps. To create .wua files:

1. Place each title in a subfolder: `{titleId}_v{version}` (e.g., `0005000e10102000_v32`)
2. Use `.wua` extension instead of `.zar`

```go
writer.MakeDir("0005000e10102000_v32", false)
writer.StartNewFile("0005000e10102000_v32/code/app.rpx")
// ... add game files
```

## API

### Writer

- `NewSimpleWriter(w io.Writer) (*Writer, error)` - Create writer
- `MakeDir(path string, recursive bool) error` - Create directory
- `StartNewFile(path string) error` - Start new file
- `AppendData(data []byte) error` - Append data to current file
- `Finalize() error` - Finalize archive
- `Close() error` - Close writer

### Reader

- `OpenFromFile(path string) (*Reader, error)` - Open from file
- `OpenFromStream(stream io.ReadSeeker) (*Reader, error)` - Open from stream
- `LookUp(path string, allowFile, allowDirectory bool) uint32` - Lookup node
- `IsFile(nodeHandle uint32) bool` - Check if node is file
- `IsDirectory(nodeHandle uint32) bool` - Check if node is directory
- `GetFileSize(nodeHandle uint32) uint64` - Get file size
- `ReadFromFile(nodeHandle uint32, offset, length uint64, buffer []byte) (uint64, error)` - Read file data
- `GetDirEntryCount(nodeHandle uint32) uint32` - Get directory entry count
- `GetDirEntry(nodeHandle uint32, index uint32) (DirEntry, bool)` - Get directory entry
- `VerifyIntegrity() error` - Verify SHA256 integrity
- `Close() error` - Close reader

## Testing

```bash
go test -v
```

## Format Compatibility

Fully compatible with original C++ ZArchive implementation. Archives created with Go can be read by C++ version and vice versa.

## License

MIT No Attribution (same as original ZArchive)
