// Package update: actualizar el sistema instalado (dos espacios A/B) y volver atras.
// Este archivo lee y escribe el bloque grubenv de GRUB sin grub-editenv.
package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	envSize   = 1024
	envHeader = "# GRUB Environment Block\n"
)

var envName = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// ParseEnv lee un bloque grubenv. Las lineas que empiezan con '#' (cabecera y relleno) se ignoran.
func ParseEnv(b []byte) (map[string]string, error) {
	if len(b) != envSize || !strings.HasPrefix(string(b), envHeader) {
		return nil, errors.New("grubenv: bloque invalido (tamano o cabecera)")
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(b[len(envHeader):]), "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		i := strings.IndexByte(line, '=')
		if i <= 0 || !envName.MatchString(line[:i]) {
			return nil, fmt.Errorf("grubenv: linea invalida %q", line)
		}
		out[line[:i]] = unescapeVal(line[i+1:])
	}
	return out, nil
}

// EncodeEnv arma el bloque de 1024 bytes (claves en orden alfabetico, relleno con '#').
func EncodeEnv(vars map[string]string) ([]byte, error) {
	keys := make([]string, 0, len(vars))
	for k := range vars {
		if !envName.MatchString(k) {
			return nil, fmt.Errorf("grubenv: nombre invalido %q", k)
		}
		keys = append(keys, k)
	}
	sortStrings(keys)
	var sb strings.Builder
	sb.WriteString(envHeader)
	for _, k := range keys {
		if vars[k] == "" {
			continue // en GRUB una variable vacia equivale a no existir
		}
		sb.WriteString(k + "=" + escapeVal(vars[k]) + "\n")
	}
	if sb.Len() > envSize {
		return nil, errors.New("grubenv: no cabe en 1024 bytes")
	}
	b := []byte(sb.String())
	for len(b) < envSize {
		b = append(b, '#')
	}
	return b, nil
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func escapeVal(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	return strings.ReplaceAll(v, "\n", `\n`)
}

func unescapeVal(v string) string {
	var sb strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
			if v[i] == 'n' {
				sb.WriteByte('\n')
				continue
			}
		}
		sb.WriteByte(v[i])
	}
	return sb.String()
}

// ReadEnv lee el grubenv de un archivo.
func ReadEnv(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseEnv(b)
}

// WriteEnv escribe el grubenv de forma atomica: archivo .new, fsync, renombrar.
func WriteEnv(path string, vars map[string]string) error {
	b, err := EncodeEnv(vars)
	if err != nil {
		return err
	}
	return atomicWrite(path, b)
}

func atomicWrite(path string, b []byte) error {
	tmp := path + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// syncDir pide al disco guardar la carpeta; si el sistema no lo permite (Windows) se ignora.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}
