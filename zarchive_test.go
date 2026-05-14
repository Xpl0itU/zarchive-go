package zarchive

import (
	"bytes"
	"os"
	"testing"
)

func TestWriteAndRead(t *testing.T) {
	var buf bytes.Buffer

	writer, err := NewSimpleWriter(&buf)
	if err != nil {
		t.Fatalf("NewSimpleWriter failed: %v", err)
	}

	if err := writer.MakeDir("testdir", false); err != nil {
		t.Fatalf("MakeDir failed: %v", err)
	}

	if err := writer.StartNewFile("testdir/file1.txt"); err != nil {
		t.Fatalf("StartNewFile failed: %v", err)
	}

	testData := []byte("Hello, ZArchive!")
	if err := writer.AppendData(testData); err != nil {
		t.Fatalf("AppendData failed: %v", err)
	}

	if err := writer.StartNewFile("testdir/file2.txt"); err != nil {
		t.Fatalf("StartNewFile failed: %v", err)
	}

	testData2 := []byte("Second file content")
	if err := writer.AppendData(testData2); err != nil {
		t.Fatalf("AppendData failed: %v", err)
	}

	if err := writer.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}

	writer.Close()

	reader, err := OpenFromStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("OpenFromStream failed: %v", err)
	}
	defer reader.Close()

	rootHandle := reader.LookUp("", true, true)
	if rootHandle == InvalidNode {
		t.Fatal("Root node not found")
	}

	if !reader.IsDirectory(rootHandle) {
		t.Fatal("Root should be directory")
	}

	dirHandle := reader.LookUp("testdir", false, true)
	if dirHandle == InvalidNode {
		t.Fatal("testdir not found")
	}

	if !reader.IsDirectory(dirHandle) {
		t.Fatal("testdir should be directory")
	}

	fileHandle := reader.LookUp("testdir/file1.txt", true, false)
	if fileHandle == InvalidNode {
		t.Fatal("file1.txt not found")
	}

	if !reader.IsFile(fileHandle) {
		t.Fatal("file1.txt should be file")
	}

	fileSize := reader.GetFileSize(fileHandle)
	if fileSize != uint64(len(testData)) {
		t.Fatalf("file size mismatch: got %d, want %d", fileSize, len(testData))
	}

	readBuf := make([]byte, fileSize)
	n, err := reader.ReadFromFile(fileHandle, 0, fileSize, readBuf)
	if err != nil {
		t.Fatalf("ReadFromFile failed: %v", err)
	}

	if n != fileSize {
		t.Fatalf("read size mismatch: got %d, want %d", n, fileSize)
	}

	if !bytes.Equal(readBuf, testData) {
		t.Fatalf("data mismatch: got %q, want %q", readBuf, testData)
	}

	file2Handle := reader.LookUp("testdir/file2.txt", true, false)
	if file2Handle == InvalidNode {
		t.Fatal("file2.txt not found")
	}

	file2Size := reader.GetFileSize(file2Handle)
	readBuf2 := make([]byte, file2Size)
	n2, err := reader.ReadFromFile(file2Handle, 0, file2Size, readBuf2)
	if err != nil {
		t.Fatalf("ReadFromFile failed: %v", err)
	}

	if n2 != file2Size {
		t.Fatalf("read size mismatch: got %d, want %d", n2, file2Size)
	}

	if !bytes.Equal(readBuf2, testData2) {
		t.Fatalf("data mismatch: got %q, want %q", readBuf2, testData2)
	}
}

func TestLargeFile(t *testing.T) {
	var buf bytes.Buffer

	writer, err := NewSimpleWriter(&buf)
	if err != nil {
		t.Fatalf("NewSimpleWriter failed: %v", err)
	}

	if err := writer.StartNewFile("large.bin"); err != nil {
		t.Fatalf("StartNewFile failed: %v", err)
	}

	blockSize := CompressedBlockSize
	numBlocks := 5
	totalSize := blockSize * numBlocks

	testBlock := make([]byte, blockSize)
	for i := 0; i < blockSize; i++ {
		testBlock[i] = byte(i % 256)
	}

	for i := 0; i < numBlocks; i++ {
		if err := writer.AppendData(testBlock); err != nil {
			t.Fatalf("AppendData failed: %v", err)
		}
	}

	if err := writer.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}

	writer.Close()

	reader, err := OpenFromStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("OpenFromStream failed: %v", err)
	}
	defer reader.Close()

	fileHandle := reader.LookUp("large.bin", true, false)
	if fileHandle == InvalidNode {
		t.Fatal("large.bin not found")
	}

	fileSize := reader.GetFileSize(fileHandle)
	if fileSize != uint64(totalSize) {
		t.Fatalf("file size mismatch: got %d, want %d", fileSize, totalSize)
	}

	readBuf := make([]byte, blockSize)
	for i := 0; i < numBlocks; i++ {
		offset := uint64(i * blockSize)
		n, err := reader.ReadFromFile(fileHandle, offset, uint64(blockSize), readBuf)
		if err != nil {
			t.Fatalf("ReadFromFile failed at block %d: %v", i, err)
		}

		if n != uint64(blockSize) {
			t.Fatalf("read size mismatch at block %d: got %d, want %d", i, n, blockSize)
		}

		if !bytes.Equal(readBuf, testBlock) {
			t.Fatalf("data mismatch at block %d", i)
		}
	}
}

func TestRecursiveMakeDir(t *testing.T) {
	var buf bytes.Buffer

	writer, err := NewSimpleWriter(&buf)
	if err != nil {
		t.Fatalf("NewSimpleWriter failed: %v", err)
	}

	if err := writer.MakeDir("a/b/c/d", true); err != nil {
		t.Fatalf("MakeDir recursive failed: %v", err)
	}

	if err := writer.StartNewFile("a/b/c/d/test.txt"); err != nil {
		t.Fatalf("StartNewFile failed: %v", err)
	}

	testData := []byte("nested file")
	if err := writer.AppendData(testData); err != nil {
		t.Fatalf("AppendData failed: %v", err)
	}

	if err := writer.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}

	writer.Close()

	reader, err := OpenFromStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("OpenFromStream failed: %v", err)
	}
	defer reader.Close()

	fileHandle := reader.LookUp("a/b/c/d/test.txt", true, false)
	if fileHandle == InvalidNode {
		t.Fatal("nested file not found")
	}

	fileSize := reader.GetFileSize(fileHandle)
	readBuf := make([]byte, fileSize)
	n, err := reader.ReadFromFile(fileHandle, 0, fileSize, readBuf)
	if err != nil {
		t.Fatalf("ReadFromFile failed: %v", err)
	}

	if n != fileSize {
		t.Fatalf("read size mismatch: got %d, want %d", n, fileSize)
	}

	if !bytes.Equal(readBuf, testData) {
		t.Fatalf("data mismatch: got %q, want %q", readBuf, testData)
	}
}

func TestDirIteration(t *testing.T) {
	var buf bytes.Buffer

	writer, err := NewSimpleWriter(&buf)
	if err != nil {
		t.Fatalf("NewSimpleWriter failed: %v", err)
	}

	if err := writer.MakeDir("dir1", false); err != nil {
		t.Fatalf("MakeDir failed: %v", err)
	}

	if err := writer.StartNewFile("dir1/file1.txt"); err != nil {
		t.Fatalf("StartNewFile failed: %v", err)
	}
	writer.AppendData([]byte("content1"))

	if err := writer.StartNewFile("dir1/file2.txt"); err != nil {
		t.Fatalf("StartNewFile failed: %v", err)
	}
	writer.AppendData([]byte("content2"))

	if err := writer.MakeDir("dir1/subdir", false); err != nil {
		t.Fatalf("MakeDir failed: %v", err)
	}

	if err := writer.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}

	writer.Close()

	reader, err := OpenFromStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("OpenFromStream failed: %v", err)
	}
	defer reader.Close()

	dirHandle := reader.LookUp("dir1", false, true)
	if dirHandle == InvalidNode {
		t.Fatal("dir1 not found")
	}

	count := reader.GetDirEntryCount(dirHandle)
	if count != 3 {
		t.Fatalf("dir entry count mismatch: got %d, want 3", count)
	}

	foundFiles := 0
	foundDirs := 0

	for i := uint32(0); i < count; i++ {
		entry, ok := reader.GetDirEntry(dirHandle, i)
		if !ok {
			t.Fatalf("GetDirEntry failed for index %d", i)
		}

		if entry.IsFile {
			foundFiles++
		}
		if entry.IsDirectory {
			foundDirs++
		}
	}

	if foundFiles != 2 {
		t.Fatalf("found %d files, want 2", foundFiles)
	}

	if foundDirs != 1 {
		t.Fatalf("found %d dirs, want 1", foundDirs)
	}
}

func TestCaseInsensitiveLookup(t *testing.T) {
	var buf bytes.Buffer

	writer, err := NewSimpleWriter(&buf)
	if err != nil {
		t.Fatalf("NewSimpleWriter failed: %v", err)
	}

	if err := writer.MakeDir("TestDir", false); err != nil {
		t.Fatalf("MakeDir failed: %v", err)
	}

	if err := writer.StartNewFile("TestDir/MyFile.TXT"); err != nil {
		t.Fatalf("StartNewFile failed: %v", err)
	}

	testData := []byte("case test")
	writer.AppendData(testData)

	if err := writer.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}

	writer.Close()

	reader, err := OpenFromStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("OpenFromStream failed: %v", err)
	}
	defer reader.Close()

	testCases := []string{
		"testdir/myfile.txt",
		"TESTDIR/MYFILE.TXT",
		"TestDir/MyFile.TXT",
		"testDIR/MYfile.txt",
	}

	for _, path := range testCases {
		fileHandle := reader.LookUp(path, true, false)
		if fileHandle == InvalidNode {
			t.Fatalf("lookup failed for path: %s", path)
		}

		fileSize := reader.GetFileSize(fileHandle)
		readBuf := make([]byte, fileSize)
		n, err := reader.ReadFromFile(fileHandle, 0, fileSize, readBuf)
		if err != nil {
			t.Fatalf("ReadFromFile failed for path %s: %v", path, err)
		}

		if n != fileSize || !bytes.Equal(readBuf, testData) {
			t.Fatalf("data mismatch for path: %s", path)
		}
	}
}

func TestPartialRead(t *testing.T) {
	var buf bytes.Buffer

	writer, err := NewSimpleWriter(&buf)
	if err != nil {
		t.Fatalf("NewSimpleWriter failed: %v", err)
	}

	if err := writer.StartNewFile("test.bin"); err != nil {
		t.Fatalf("StartNewFile failed: %v", err)
	}

	testData := make([]byte, 1000)
	for i := 0; i < len(testData); i++ {
		testData[i] = byte(i % 256)
	}

	writer.AppendData(testData)
	writer.Finalize()
	writer.Close()

	reader, err := OpenFromStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("OpenFromStream failed: %v", err)
	}
	defer reader.Close()

	fileHandle := reader.LookUp("test.bin", true, false)
	if fileHandle == InvalidNode {
		t.Fatal("test.bin not found")
	}

	readBuf := make([]byte, 100)
	n, err := reader.ReadFromFile(fileHandle, 50, 100, readBuf)
	if err != nil {
		t.Fatalf("ReadFromFile failed: %v", err)
	}

	if n != 100 {
		t.Fatalf("read size mismatch: got %d, want 100", n)
	}

	if !bytes.Equal(readBuf, testData[50:150]) {
		t.Fatal("partial read data mismatch")
	}
}

func TestRealFile(t *testing.T) {
	tmpFile := "/tmp/test_zarchive.zar"
	defer os.Remove(tmpFile)

	f, err := os.Create(tmpFile)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	writer, err := NewSimpleWriter(f)
	if err != nil {
		t.Fatalf("NewSimpleWriter failed: %v", err)
	}

	if err := writer.StartNewFile("test.txt"); err != nil {
		t.Fatalf("StartNewFile failed: %v", err)
	}

	testData := []byte("Real file test")
	writer.AppendData(testData)
	writer.Finalize()
	writer.Close()
	f.Close()

	reader, err := OpenFromFile(tmpFile)
	if err != nil {
		t.Fatalf("OpenFromFile failed: %v", err)
	}
	defer reader.Close()

	fileHandle := reader.LookUp("test.txt", true, false)
	if fileHandle == InvalidNode {
		t.Fatal("test.txt not found")
	}

	fileSize := reader.GetFileSize(fileHandle)
	readBuf := make([]byte, fileSize)
	n, err := reader.ReadFromFile(fileHandle, 0, fileSize, readBuf)
	if err != nil {
		t.Fatalf("ReadFromFile failed: %v", err)
	}

	if n != fileSize || !bytes.Equal(readBuf, testData) {
		t.Fatal("data mismatch")
	}
}
