package zarchive

import (
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"sort"
	"strings"

	"github.com/klauspost/compress/zstd"
)

type Writer struct {
	cbNewOutputFile  func(partIndex int32)
	cbWriteOutputData func(data []byte)

	rootNode                PathNode
	currentFileNode         *PathNode
	nodeNames               []string
	nodeNameOffsets         []uint32
	nodeNameLookup          map[string]uint32

	footer                  Footer
	currentWriteBuffer      []byte
	currentCompressedWriteIndex uint64
	currentInputOffset      uint64

	numWrittenOffsetRecords uint64
	compressionOffsetRecords []CompressionOffsetRecord

	mainShaCtx              hash.Hash
	integritySha            [32]byte

	encoder                 *zstd.Encoder
}

type PathNode struct {
	isFile    bool
	nameIndex uint32
	subnodes  []*PathNode

	fileOffset uint64
	fileSize   uint64

	nodeStartIndex uint32
}

func NewWriter(cbNewOutputFile func(partIndex int32), cbWriteOutputData func(data []byte)) (*Writer, error) {
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return nil, err
	}

	w := &Writer{
		cbNewOutputFile:   cbNewOutputFile,
		cbWriteOutputData: cbWriteOutputData,
		nodeNameLookup:    make(map[string]uint32),
		mainShaCtx:        sha256.New(),
		encoder:           encoder,
	}

	w.rootNode.nameIndex = 0xFFFFFFFF
	w.cbNewOutputFile(-1)

	return w, nil
}

func (w *Writer) Close() error {
	w.encoder.Close()
	return nil
}

func (w *Writer) getNodeByPath(root *PathNode, path string) *PathNode {
	currentNode := &w.rootNode
	remaining := path

	for {
		nodeName, rest, ok := GetNextPathNode(remaining)
		if !ok {
			break
		}
		remaining = rest

		nextSubnode := w.findSubnodeByName(currentNode, nodeName)
		if nextSubnode == nil || nextSubnode.isFile {
			return nil
		}
		currentNode = nextSubnode
	}

	return currentNode
}

func (w *Writer) findSubnodeByName(parent *PathNode, nodeName string) *PathNode {
	for _, node := range parent.subnodes {
		itName := w.nodeNames[node.nameIndex]
		if CompareNodeNameBool(itName, nodeName) {
			return node
		}
	}
	return nil
}

func (w *Writer) StartNewFile(path string) error {
	w.currentFileNode = nil

	dir, filename := SplitFilenameFromPath(path)
	dirNode := w.getNodeByPath(&w.rootNode, dir)
	if dirNode == nil {
		return errors.New("directory not found")
	}

	if w.findSubnodeByName(dirNode, filename) != nil {
		return errors.New("file already exists")
	}

	nameIndex := w.createNameEntry(filename)
	newNode := &PathNode{
		isFile:     true,
		nameIndex:  nameIndex,
		fileOffset: w.currentInputOffset,
	}

	dirNode.subnodes = append(dirNode.subnodes, newNode)
	w.currentFileNode = newNode

	return nil
}

func (w *Writer) AppendData(data []byte) error {
	if w.currentFileNode == nil {
		return errors.New("no active file")
	}

	w.currentWriteBuffer = append(w.currentWriteBuffer, data...)
	w.currentFileNode.fileSize += uint64(len(data))
	w.currentInputOffset += uint64(len(data))

	for len(w.currentWriteBuffer) >= CompressedBlockSize {
		w.storeBlock(w.currentWriteBuffer[:CompressedBlockSize])
		w.currentWriteBuffer = w.currentWriteBuffer[CompressedBlockSize:]
	}

	return nil
}

func (w *Writer) MakeDir(path string, recursive bool) error {
	path = strings.TrimRight(path, "/\\")

	if !recursive {
		dir, dirName := SplitFilenameFromPath(path)
		dirNode := w.getNodeByPath(&w.rootNode, dir)
		if dirNode == nil {
			return errors.New("parent directory not found")
		}

		if w.findSubnodeByName(dirNode, dirName) != nil {
			return errors.New("directory already exists")
		}

		nameIndex := w.createNameEntry(dirName)
		newNode := &PathNode{
			isFile:    false,
			nameIndex: nameIndex,
		}
		dirNode.subnodes = append(dirNode.subnodes, newNode)
	} else {
		currentNode := &w.rootNode
		remaining := path

		for {
			nodeName, rest, ok := GetNextPathNode(remaining)
			if !ok {
				break
			}
			remaining = rest

			nextSubnode := w.findSubnodeByName(currentNode, nodeName)
			if nextSubnode != nil && nextSubnode.isFile {
				return errors.New("path contains file")
			}

			if nextSubnode == nil {
				nameIndex := w.createNameEntry(nodeName)
				newNode := &PathNode{
					isFile:    false,
					nameIndex: nameIndex,
				}
				currentNode.subnodes = append(currentNode.subnodes, newNode)
				nextSubnode = newNode
			}

			currentNode = nextSubnode
		}
	}

	return nil
}

func (w *Writer) createNameEntry(name string) uint32 {
	if idx, ok := w.nodeNameLookup[name]; ok {
		return idx
	}

	idx := uint32(len(w.nodeNames))
	w.nodeNames = append(w.nodeNames, name)
	w.nodeNameLookup[name] = idx
	return idx
}

func (w *Writer) outputData(data []byte) {
	w.cbWriteOutputData(data)
	w.currentCompressedWriteIndex += uint64(len(data))
	w.mainShaCtx.Write(data)
}

func (w *Writer) getCurrentOutputOffset() uint64 {
	return w.currentCompressedWriteIndex
}

func (w *Writer) storeBlock(uncompressedData []byte) {
	compressedWriteOffset := w.getCurrentOutputOffset()

	compressed := w.encoder.EncodeAll(uncompressedData, nil)

	var outputSize uint64
	if len(compressed) >= CompressedBlockSize {
		outputSize = CompressedBlockSize
		w.outputData(uncompressedData)
	} else {
		outputSize = uint64(len(compressed))
		w.outputData(compressed)
	}

	blockIndex := w.numWrittenOffsetRecords
	recordIndex := blockIndex / EntriesPerOffsetRecord
	entryIndex := blockIndex % EntriesPerOffsetRecord

	for uint64(len(w.compressionOffsetRecords)) <= recordIndex {
		w.compressionOffsetRecords = append(w.compressionOffsetRecords, CompressionOffsetRecord{})
	}

	if entryIndex == 0 {
		w.compressionOffsetRecords[recordIndex].BaseOffset = compressedWriteOffset
	}

	w.compressionOffsetRecords[recordIndex].Size[entryIndex] = uint16(outputSize - 1)
	w.numWrittenOffsetRecords++
}

func (w *Writer) Finalize() error {
	if len(w.currentWriteBuffer) > 0 {
		paddedBlock := make([]byte, CompressedBlockSize)
		copy(paddedBlock, w.currentWriteBuffer)
		w.storeBlock(paddedBlock)
		w.currentWriteBuffer = nil
	}

	w.footer.SectionCompressedData.Offset = 0
	w.footer.SectionCompressedData.Size = w.getCurrentOutputOffset()

	w.writeOffsetRecords()
	w.writeNameTable()
	w.writeFileTree()
	w.writeMetaData()
	w.writeFooter()

	return nil
}

func (w *Writer) writeOffsetRecords() {
	w.footer.SectionOffsetRecords.Offset = w.getCurrentOutputOffset()

	for _, record := range w.compressionOffsetRecords {
		data := WriteCompressionOffsetRecord(record)
		w.outputData(data)
	}

	w.footer.SectionOffsetRecords.Size = w.getCurrentOutputOffset() - w.footer.SectionOffsetRecords.Offset
}

func (w *Writer) writeNameTable() {
	w.footer.SectionNames.Offset = w.getCurrentOutputOffset()

	w.nodeNameOffsets = make([]uint32, len(w.nodeNames)+1)
	currentOffset := uint32(0)

	w.outputData([]byte{0})
	w.nodeNameOffsets[0] = 0
	currentOffset = 1

	for i, name := range w.nodeNames {
		w.nodeNameOffsets[i+1] = currentOffset
		nameBytes := []byte(name)
		w.outputData(nameBytes)
		w.outputData([]byte{0})
		currentOffset += uint32(len(nameBytes)) + 1
	}

	w.footer.SectionNames.Size = w.getCurrentOutputOffset() - w.footer.SectionNames.Offset
}

func (w *Writer) writeFileTree() {
	var nodeQueue []*PathNode

	nodeQueue = append(nodeQueue, &w.rootNode)
	currentIndex := uint32(1)

	for len(nodeQueue) > 0 {
		node := nodeQueue[0]
		nodeQueue = nodeQueue[1:]

		if node.isFile {
			node.nodeStartIndex = 0xFFFFFFFF
			continue
		}

		sort.Slice(node.subnodes, func(i, j int) bool {
			name1 := w.nodeNames[node.subnodes[i].nameIndex]
			name2 := w.nodeNames[node.subnodes[j].nameIndex]
			return CompareNodeName(name1, name2) < 0
		})

		node.nodeStartIndex = currentIndex
		currentIndex += uint32(len(node.subnodes))

		for _, subnode := range node.subnodes {
			nodeQueue = append(nodeQueue, subnode)
		}
	}

	w.footer.SectionFileTree.Offset = w.getCurrentOutputOffset()

	nodeQueue = append(nodeQueue, &w.rootNode)

	for len(nodeQueue) > 0 {
		node := nodeQueue[0]
		nodeQueue = nodeQueue[1:]

		var entry FileDirectoryEntry

		if node == &w.rootNode {
			entry.SetTypeAndNameOffset(false, 0x7FFFFFFF)
		} else {
			nameOffset := w.nodeNameOffsets[node.nameIndex+1]
			entry.SetTypeAndNameOffset(node.isFile, nameOffset)
		}

		if node.isFile {
			entry.SetFileOffset(node.fileOffset)
			entry.SetFileSize(node.fileSize)
		} else {
			entry.SetDirStartIndex(node.nodeStartIndex)
			entry.SetDirCount(uint32(len(node.subnodes)))
			for _, subnode := range node.subnodes {
				nodeQueue = append(nodeQueue, subnode)
			}
		}

		data := WriteFileDirectoryEntry(entry)
		w.outputData(data)
	}

	w.footer.SectionFileTree.Size = w.getCurrentOutputOffset() - w.footer.SectionFileTree.Offset
}

func (w *Writer) writeMetaData() {
	w.footer.SectionMetaDirectory.Offset = w.getCurrentOutputOffset()
	w.footer.SectionMetaDirectory.Size = 0

	w.footer.SectionMetaData.Offset = w.getCurrentOutputOffset()
	w.footer.SectionMetaData.Size = 0
}

func (w *Writer) writeFooter() {
	w.footer.Magic = FooterMagic
	w.footer.Version = FooterVersion
	w.footer.TotalSize = w.getCurrentOutputOffset() + 144

	footerData := WriteFooter(w.footer)

	for i := 96; i < 128; i++ {
		footerData[i] = 0
	}

	w.mainShaCtx.Write(footerData)
	copy(w.integritySha[:], w.mainShaCtx.Sum(nil))

	copy(footerData[96:128], w.integritySha[:])

	w.cbWriteOutputData(footerData)
}

type SimpleWriter struct {
	writer io.Writer
}

func NewSimpleWriter(w io.Writer) (*Writer, error) {
	sw := &SimpleWriter{writer: w}
	return NewWriter(
		func(partIndex int32) {},
		func(data []byte) {
			sw.writer.Write(data)
		},
	)
}
