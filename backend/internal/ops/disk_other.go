//go:build !unix

package ops

func statFilesystem(_ string) (totalBytes, availBytes uint64, err error) {
	return 0, 0, nil
}
