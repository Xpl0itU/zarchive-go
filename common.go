package zarchive

import (
	"encoding/binary"
	"strings"
)

const (
	CompressedBlockSize      = 64 * 1024
	EntriesPerOffsetRecord   = 16
	FooterMagic       uint32 = 0x169f52d6
	FooterVersion     uint32 = 0x61bf3a01
)

type CompressionOffsetRecord struct {
	BaseOffset uint64
	Size       [EntriesPerOffsetRecord]uint16
}

type FileDirectoryEntry struct {
	NameOffsetAndTypeFlag uint32
	FileOffsetLow         uint32
	FileSizeLow           uint32
	FileOffsetAndSizeHigh uint32
}

func (e *FileDirectoryEntry) IsFile() bool {
	return (e.NameOffsetAndTypeFlag & 0x80000000) != 0
}

func (e *FileDirectoryEntry) GetNameOffset() uint32 {
	return e.NameOffsetAndTypeFlag & 0x7FFFFFFF
}

func (e *FileDirectoryEntry) GetFileOffset() uint64 {
	fileOffset := uint64(e.FileOffsetLow)
	fileOffset |= uint64(e.FileOffsetAndSizeHigh&0xFFFF) << 32
	return fileOffset
}

func (e *FileDirectoryEntry) GetFileSize() uint64 {
	fileSize := uint64(e.FileSizeLow)
	fileSize |= uint64(e.FileOffsetAndSizeHigh&0xFFFF0000) << 16
	return fileSize
}

func (e *FileDirectoryEntry) SetFileOffset(offset uint64) {
	e.FileOffsetLow = uint32(offset)
	e.FileOffsetAndSizeHigh &= 0xFFFF0000
	e.FileOffsetAndSizeHigh |= uint32(offset>>32) & 0xFFFF
}

func (e *FileDirectoryEntry) SetFileSize(size uint64) {
	e.FileSizeLow = uint32(size)
	e.FileOffsetAndSizeHigh &= 0x0000FFFF
	e.FileOffsetAndSizeHigh |= uint32(size>>16) & 0xFFFF0000
}

func (e *FileDirectoryEntry) SetTypeAndNameOffset(isFile bool, nameOffset uint32) {
	e.NameOffsetAndTypeFlag = nameOffset & 0x7FFFFFFF
	if isFile {
		e.NameOffsetAndTypeFlag |= 0x80000000
	}
}

func (e *FileDirectoryEntry) GetDirStartIndex() uint32 {
	return e.FileOffsetLow
}

func (e *FileDirectoryEntry) GetDirCount() uint32 {
	return e.FileSizeLow
}

func (e *FileDirectoryEntry) SetDirStartIndex(idx uint32) {
	e.FileOffsetLow = idx
}

func (e *FileDirectoryEntry) SetDirCount(count uint32) {
	e.FileSizeLow = count
}

type OffsetInfo struct {
	Offset uint64
	Size   uint64
}

func (o *OffsetInfo) IsWithinValidRange(fileSize uint64) bool {
	return (o.Offset + o.Size) <= fileSize
}

type Footer struct {
	SectionCompressedData OffsetInfo
	SectionOffsetRecords  OffsetInfo
	SectionNames          OffsetInfo
	SectionFileTree       OffsetInfo
	SectionMetaDirectory  OffsetInfo
	SectionMetaData       OffsetInfo
	IntegrityHash         [32]byte
	TotalSize             uint64
	Version               uint32
	Magic                 uint32
}

func ReadCompressionOffsetRecord(data []byte) CompressionOffsetRecord {
	var rec CompressionOffsetRecord
	rec.BaseOffset = binary.BigEndian.Uint64(data[0:8])
	for i := 0; i < EntriesPerOffsetRecord; i++ {
		rec.Size[i] = binary.BigEndian.Uint16(data[8+i*2 : 10+i*2])
	}
	return rec
}

func WriteCompressionOffsetRecord(rec CompressionOffsetRecord) []byte {
	data := make([]byte, 40)
	binary.BigEndian.PutUint64(data[0:8], rec.BaseOffset)
	for i := 0; i < EntriesPerOffsetRecord; i++ {
		binary.BigEndian.PutUint16(data[8+i*2:10+i*2], rec.Size[i])
	}
	return data
}

func ReadFileDirectoryEntry(data []byte) FileDirectoryEntry {
	var entry FileDirectoryEntry
	entry.NameOffsetAndTypeFlag = binary.BigEndian.Uint32(data[0:4])
	entry.FileOffsetLow = binary.BigEndian.Uint32(data[4:8])
	entry.FileSizeLow = binary.BigEndian.Uint32(data[8:12])
	entry.FileOffsetAndSizeHigh = binary.BigEndian.Uint32(data[12:16])
	return entry
}

func WriteFileDirectoryEntry(entry FileDirectoryEntry) []byte {
	data := make([]byte, 16)
	binary.BigEndian.PutUint32(data[0:4], entry.NameOffsetAndTypeFlag)
	binary.BigEndian.PutUint32(data[4:8], entry.FileOffsetLow)
	binary.BigEndian.PutUint32(data[8:12], entry.FileSizeLow)
	binary.BigEndian.PutUint32(data[12:16], entry.FileOffsetAndSizeHigh)
	return data
}

func ReadFooter(data []byte) Footer {
	var footer Footer
	footer.SectionCompressedData.Offset = binary.BigEndian.Uint64(data[0:8])
	footer.SectionCompressedData.Size = binary.BigEndian.Uint64(data[8:16])
	footer.SectionOffsetRecords.Offset = binary.BigEndian.Uint64(data[16:24])
	footer.SectionOffsetRecords.Size = binary.BigEndian.Uint64(data[24:32])
	footer.SectionNames.Offset = binary.BigEndian.Uint64(data[32:40])
	footer.SectionNames.Size = binary.BigEndian.Uint64(data[40:48])
	footer.SectionFileTree.Offset = binary.BigEndian.Uint64(data[48:56])
	footer.SectionFileTree.Size = binary.BigEndian.Uint64(data[56:64])
	footer.SectionMetaDirectory.Offset = binary.BigEndian.Uint64(data[64:72])
	footer.SectionMetaDirectory.Size = binary.BigEndian.Uint64(data[72:80])
	footer.SectionMetaData.Offset = binary.BigEndian.Uint64(data[80:88])
	footer.SectionMetaData.Size = binary.BigEndian.Uint64(data[88:96])
	copy(footer.IntegrityHash[:], data[96:128])
	footer.TotalSize = binary.BigEndian.Uint64(data[128:136])
	footer.Version = binary.BigEndian.Uint32(data[136:140])
	footer.Magic = binary.BigEndian.Uint32(data[140:144])
	return footer
}

func WriteFooter(footer Footer) []byte {
	data := make([]byte, 144)
	binary.BigEndian.PutUint64(data[0:8], footer.SectionCompressedData.Offset)
	binary.BigEndian.PutUint64(data[8:16], footer.SectionCompressedData.Size)
	binary.BigEndian.PutUint64(data[16:24], footer.SectionOffsetRecords.Offset)
	binary.BigEndian.PutUint64(data[24:32], footer.SectionOffsetRecords.Size)
	binary.BigEndian.PutUint64(data[32:40], footer.SectionNames.Offset)
	binary.BigEndian.PutUint64(data[40:48], footer.SectionNames.Size)
	binary.BigEndian.PutUint64(data[48:56], footer.SectionFileTree.Offset)
	binary.BigEndian.PutUint64(data[56:64], footer.SectionFileTree.Size)
	binary.BigEndian.PutUint64(data[64:72], footer.SectionMetaDirectory.Offset)
	binary.BigEndian.PutUint64(data[72:80], footer.SectionMetaDirectory.Size)
	binary.BigEndian.PutUint64(data[80:88], footer.SectionMetaData.Offset)
	binary.BigEndian.PutUint64(data[88:96], footer.SectionMetaData.Size)
	copy(data[96:128], footer.IntegrityHash[:])
	binary.BigEndian.PutUint64(data[128:136], footer.TotalSize)
	binary.BigEndian.PutUint32(data[136:140], footer.Version)
	binary.BigEndian.PutUint32(data[140:144], footer.Magic)
	return data
}

func GetNextPathNode(path string) (node string, remaining string, ok bool) {
	path = strings.TrimLeft(path, "/\\")
	if path == "" {
		return "", "", false
	}
	idx := strings.IndexAny(path, "/\\")
	if idx == -1 {
		return path, "", true
	}
	return path[:idx], path[idx:], true
}

func SplitFilenameFromPath(path string) (dir string, filename string) {
	if path == "" {
		return "", ""
	}
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' || path[i] == '\\' {
			return path[:i+1], path[i+1:]
		}
	}
	return "", path
}

func CompareNodeName(n1, n2 string) int {
	minLen := len(n1)
	if len(n2) < minLen {
		minLen = len(n2)
	}
	for i := 0; i < minLen; i++ {
		c1 := n1[i]
		c2 := n2[i]
		if c1 >= 'A' && c1 <= 'Z' {
			c1 = c1 - 'A' + 'a'
		}
		if c2 >= 'A' && c2 <= 'Z' {
			c2 = c2 - 'A' + 'a'
		}
		if c1 != c2 {
			return int(c2) - int(c1)
		}
	}
	if len(n1) < len(n2) {
		return 1
	}
	if len(n1) > len(n2) {
		return -1
	}
	return 0
}

func CompareNodeNameBool(n1, n2 string) bool {
	return CompareNodeName(n1, n2) == 0
}

func GetName(nameTable []byte, offset uint32) string {
	if int(offset) >= len(nameTable) {
		return ""
	}
	end := offset
	for end < uint32(len(nameTable)) && nameTable[end] != 0 {
		end++
	}
	return string(nameTable[offset:end])
}
