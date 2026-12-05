package projectassets

import (
	"fmt"
	"os"
	"reflect"
)

type mediaFDVersion struct {
	info                 os.FileInfo
	seconds, nanoseconds int64
}

func mediaVersion(file *os.File) (mediaFDVersion, error) {
	if file == nil {
		return mediaFDVersion{}, fmt.Errorf("media descriptor missing")
	}
	info, err := file.Stat()
	if err != nil {
		return mediaFDVersion{}, err
	}
	if !info.Mode().IsRegular() {
		return mediaFDVersion{}, fmt.Errorf("media descriptor is not regular")
	}
	stat := reflect.ValueOf(info.Sys())
	if !stat.IsValid() {
		return mediaFDVersion{}, fmt.Errorf("file change-time unavailable")
	}
	if stat.Kind() == reflect.Pointer {
		stat = stat.Elem()
	}
	if stat.Kind() != reflect.Struct {
		return mediaFDVersion{}, fmt.Errorf("file change-time unavailable")
	}
	// Darwin uses Ctimespec; Linux uses Ctim. Fail closed on a platform without
	// the kernel change-time rather than treating restored mtime as stability.
	for _, name := range []string{"Ctimespec", "Ctim"} {
		value := stat.FieldByName(name)
		if value.IsValid() && value.Kind() == reflect.Struct {
			sec, nsec := value.FieldByName("Sec"), value.FieldByName("Nsec")
			if sec.IsValid() && nsec.IsValid() && sec.CanInt() && nsec.CanInt() {
				return mediaFDVersion{info, sec.Int(), nsec.Int()}, nil
			}
		}
	}
	return mediaFDVersion{}, fmt.Errorf("file change-time unavailable")
}
func (v mediaFDVersion) matches(file *os.File) error {
	now, err := mediaVersion(file)
	if err != nil {
		return err
	}
	if !os.SameFile(v.info, now.info) || v.info.Size() != now.info.Size() || v.info.Mode() != now.info.Mode() || !v.info.ModTime().Equal(now.info.ModTime()) || v.seconds != now.seconds || v.nanoseconds != now.nanoseconds {
		return mediaInvalid("素材描述符版本已变化")
	}
	return nil
}
