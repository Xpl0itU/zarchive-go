package zarchive

import (
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"sync"

	"github.com/klauspost/compress/zstd"
)

const InvalidNode uint32 = 0xFFFFFFFF

type Reader struct {
	stream               io.ReadSeeker
	offsetRecords        []CompressionOffsetRecord
	nameTable            []byte
	fileTree             []FileDirectoryEntry
	compressedDataOffset uint64
	compressedDataSize   uint64
	blockCount           uint64

	cacheMutex           sync.Mutex
	cacheBlocks          map[uint64][]byte
	blockDecompressionBuf []byte
	decoder              *zstd.Decoder
}

type DirEntry struct {
	Name        string
	IsFile      bool
	IsDirectory bool
	Size        uint64
}

func OpenFromFile(path string) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return OpenFromStream(f)
}

func OpenFromStream(stream io.ReadSeeker) (*Reader, error) {
	fileSize, err := stream.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}

	if fileSize <= 144 {
		return nil, errors.New("file too small")
	}

	footerData := make([]byte, 144)
	if _, err := stream.Seek(fileSize-144, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(stream, footerData); err != nil {
		return nil, err
	}

	footer := ReadFooter(footerData)

	if footer.Magic != FooterMagic {
		return nil, errors.New("invalid magic")
	}
	if footer.Version != FooterVersion {
		return nil, errors.New("invalid version")
	}
	if footer.TotalSize != uint64(fileSize) {
		return nil, errors.New("size mismatch")
	}

	if !footer.SectionCompressedData.IsWithinValidRange(uint64(fileSize)) ||
		!footer.SectionOffsetRecords.IsWithinValidRange(uint64(fileSize)) ||
		!footer.SectionNames.IsWithinValidRange(uint64(fileSize)) ||
		!footer.SectionFileTree.IsWithinValidRange(uint64(fileSize)) ||
		!footer.SectionMetaDirectory.IsWithinValidRange(uint64(fileSize)) ||
		!footer.SectionMetaData.IsWithinValidRange(uint64(fileSize)) {
		return nil, errors.New("invalid section offsets")
	}

	if footer.SectionOffsetRecords.Size > 0xFFFFFFFF ||
		footer.SectionNames.Size > 0x7FFFFFFF ||
		footer.SectionFileTree.Size > 0xFFFFFFFF {
		return nil, errors.New("section too large")
	}

	offsetRecordsSize := footer.SectionOffsetRecords.Size
	if offsetRecordsSize%40 != 0 {
		return nil, errors.New("invalid offset records size")
	}
	offsetRecordsCount := offsetRecordsSize / 40

	offsetRecordsData := make([]byte, offsetRecordsSize)
	if _, err := stream.Seek(int64(footer.SectionOffsetRecords.Offset), io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(stream, offsetRecordsData); err != nil {
		return nil, err
	}

	offsetRecords := make([]CompressionOffsetRecord, offsetRecordsCount)
	for i := uint64(0); i < offsetRecordsCount; i++ {
		offsetRecords[i] = ReadCompressionOffsetRecord(offsetRecordsData[i*40 : (i+1)*40])
	}

	nameTable := make([]byte, footer.SectionNames.Size)
	if _, err := stream.Seek(int64(footer.SectionNames.Offset), io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(stream, nameTable); err != nil {
		return nil, err
	}

	fileTreeSize := footer.SectionFileTree.Size
	if fileTreeSize%16 != 0 {
		return nil, errors.New("invalid file tree size")
	}
	fileTreeCount := fileTreeSize / 16

	fileTreeData := make([]byte, fileTreeSize)
	if _, err := stream.Seek(int64(footer.SectionFileTree.Offset), io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(stream, fileTreeData); err != nil {
		return nil, err
	}

	fileTree := make([]FileDirectoryEntry, fileTreeCount)
	for i := uint64(0); i < fileTreeCount; i++ {
		fileTree[i] = ReadFileDirectoryEntry(fileTreeData[i*16 : (i+1)*16])
	}

	if len(fileTree) == 0 || fileTree[0].IsFile() {
		return nil, errors.New("invalid root node")
	}

	rootName := GetName(nameTable, fileTree[0].GetNameOffset())
	if rootName != "" {
		return nil, errors.New("root must have empty name")
	}

	decoder, err := zstd.NewReader(nil)
	if err != nil {
		return nil, err
	}

	return &Reader{
		stream:                stream,
		offsetRecords:         offsetRecords,
		nameTable:             nameTable,
		fileTree:              fileTree,
		compressedDataOffset:  footer.SectionCompressedData.Offset,
		compressedDataSize:    footer.SectionCompressedData.Size,
		blockCount:            uint64(len(offsetRecords)) * EntriesPerOffsetRecord,
		cacheBlocks:           make(map[uint64][]byte),
		blockDecompressionBuf: make([]byte, CompressedBlockSize),
		decoder:               decoder,
	}, nil
}

func (r *Reader) Close() error {
	r.decoder.Close()
	if closer, ok := r.stream.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

func (r *Reader) LookUp(path string, allowFile, allowDirectory bool) uint32 {
	currentNode := uint32(0)
	remaining := path

	for {
		nodeName, rest, ok := GetNextPathNode(remaining)
		if !ok {
			return currentNode
		}
		remaining = rest

		if int(currentNode) >= len(r.fileTree) {
			return InvalidNode
		}

		entry := r.fileTree[currentNode]
		if entry.IsFile() {
			return InvalidNode
		}

		startIdx := entry.GetDirStartIndex()
		count := entry.GetDirCount()
		endIdx := startIdx + count

		found := false
		for i := startIdx; i < endIdx; i++ {
			if int(i) >= len(r.fileTree) {
				return InvalidNode
			}
			candidate := r.fileTree[i]
			candidateName := GetName(r.nameTable, candidate.GetNameOffset())
			if CompareNodeNameBool(candidateName, nodeName) {
				currentNode = i
				found = true
				break
			}
		}

		if !found {
			return InvalidNode
		}
	}
}

func (r *Reader) IsDirectory(nodeHandle uint32) bool {
	if int(nodeHandle) >= len(r.fileTree) {
		return false
	}
	return !r.fileTree[nodeHandle].IsFile()
}

func (r *Reader) IsFile(nodeHandle uint32) bool {
	if int(nodeHandle) >= len(r.fileTree) {
		return false
	}
	return r.fileTree[nodeHandle].IsFile()
}

func (r *Reader) GetDirEntryCount(nodeHandle uint32) uint32 {
	if int(nodeHandle) >= len(r.fileTree) || r.fileTree[nodeHandle].IsFile() {
		return 0
	}
	return r.fileTree[nodeHandle].GetDirCount()
}

func (r *Reader) GetDirEntry(nodeHandle uint32, index uint32) (DirEntry, bool) {
	if int(nodeHandle) >= len(r.fileTree) || r.fileTree[nodeHandle].IsFile() {
		return DirEntry{}, false
	}

	entry := r.fileTree[nodeHandle]
	startIdx := entry.GetDirStartIndex()
	count := entry.GetDirCount()

	if index >= count {
		return DirEntry{}, false
	}

	childIdx := startIdx + index
	if int(childIdx) >= len(r.fileTree) {
		return DirEntry{}, false
	}

	child := r.fileTree[childIdx]
	name := GetName(r.nameTable, child.GetNameOffset())

	dirEntry := DirEntry{
		Name:        name,
		IsFile:      child.IsFile(),
		IsDirectory: !child.IsFile(),
	}

	if child.IsFile() {
		dirEntry.Size = child.GetFileSize()
	}

	return dirEntry, true
}

func (r *Reader) GetFileSize(nodeHandle uint32) uint64 {
	if int(nodeHandle) >= len(r.fileTree) || !r.fileTree[nodeHandle].IsFile() {
		return 0
	}
	return r.fileTree[nodeHandle].GetFileSize()
}

func (r *Reader) ReadFromFile(nodeHandle uint32, offset uint64, length uint64, buffer []byte) (uint64, error) {
	if int(nodeHandle) >= len(r.fileTree) || !r.fileTree[nodeHandle].IsFile() {
		return 0, errors.New("invalid node or not a file")
	}

	entry := r.fileTree[nodeHandle]
	fileOffset := entry.GetFileOffset()
	fileSize := entry.GetFileSize()

	if offset >= fileSize {
		return 0, nil
	}

	if offset+length > fileSize {
		length = fileSize - offset
	}

	if uint64(len(buffer)) < length {
		length = uint64(len(buffer))
	}

	rawReadOffset := fileOffset + offset
	bytesRead := uint64(0)
	for bytesRead < length {
		blockIndex := rawReadOffset / CompressedBlockSize
		blockOffset := rawReadOffset % CompressedBlockSize
		blockRemaining := CompressedBlockSize - blockOffset
		toRead := length - bytesRead
		if toRead > blockRemaining {
			toRead = blockRemaining
		}

		blockData, err := r.getCachedBlock(blockIndex)
		if err != nil {
			return bytesRead, err
		}

		copy(buffer[bytesRead:bytesRead+toRead], blockData[blockOffset:blockOffset+toRead])
		bytesRead += toRead
		rawReadOffset += toRead
	}

	return bytesRead, nil
}

func (r *Reader) getCachedBlock(blockIndex uint64) ([]byte, error) {
	r.cacheMutex.Lock()
	defer r.cacheMutex.Unlock()

	if data, ok := r.cacheBlocks[blockIndex]; ok {
		return data, nil
	}

	data, err := r.loadBlock(blockIndex)
	if err != nil {
		return nil, err
	}

	r.cacheBlocks[blockIndex] = data

	if len(r.cacheBlocks) > 64 {
		for k := range r.cacheBlocks {
			delete(r.cacheBlocks, k)
			break
		}
	}

	return data, nil
}

func (r *Reader) loadBlock(blockIndex uint64) ([]byte, error) {
	if blockIndex >= r.blockCount {
		return nil, errors.New("block index out of range")
	}

	recordIndex := blockIndex / EntriesPerOffsetRecord
	entryIndex := blockIndex % EntriesPerOffsetRecord

	if recordIndex >= uint64(len(r.offsetRecords)) {
		return nil, errors.New("record index out of range")
	}

	record := r.offsetRecords[recordIndex]
	compressedOffset := record.BaseOffset

	for i := uint64(0); i < entryIndex; i++ {
		compressedOffset += uint64(record.Size[i]) + 1
	}

	compressedSize := uint64(record.Size[entryIndex]) + 1

	compressedData := make([]byte, compressedSize)
	if _, err := r.stream.Seek(int64(r.compressedDataOffset+compressedOffset), io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(r.stream, compressedData); err != nil {
		return nil, err
	}

	if compressedSize == CompressedBlockSize {
		return compressedData, nil
	}

	decompressed, err := r.decoder.DecodeAll(compressedData, r.blockDecompressionBuf[:0])
	if err != nil {
		return nil, err
	}

	result := make([]byte, len(decompressed))
	copy(result, decompressed)
	return result, nil
}

func (r *Reader) VerifyIntegrity() error {
	if _, err := r.stream.Seek(0, io.SeekStart); err != nil {
		return err
	}

	h := sha256.New()
	fileSize, err := r.stream.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}

	if _, err := r.stream.Seek(0, io.SeekStart); err != nil {
		return err
	}

	if _, err := io.CopyN(h, r.stream, fileSize-144); err != nil {
		return err
	}

	footerData := make([]byte, 144)
	if _, err := io.ReadFull(r.stream, footerData); err != nil {
		return err
	}

	footer := ReadFooter(footerData)
	footerData[96] = 0
	for i := 97; i < 128; i++ {
		footerData[i] = 0
	}
	h.Write(footerData)

	computed := h.Sum(nil)
	for i := 0; i < 32; i++ {
		if computed[i] != footer.IntegrityHash[i] {
			return errors.New("integrity check failed")
		}
	}

	return nil
}
