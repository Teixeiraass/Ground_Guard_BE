// firmware-sign signs a firmware release offline.
//
// The private key must stay with whoever builds releases (a developer
// machine or a CI secret) and never be copied to the API server: the API
// only holds the public key and checks the signature on upload.
//
//	go run ./cmd/firmware-sign -key keys/firmware_signing.pem -version 1.1.0 -file firmware.bin
//
// It prints the signature to send in the `signature` field of
// POST /api/v1/admin/firmware.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Teixeiraass/ground_guard_be/util"
)

func main() {
	keyPath := flag.String("key", "", "path to the ECDSA P-256 private key (PEM)")
	version := flag.String("version", "", "release version, e.g. 1.1.0")
	filePath := flag.String("file", "", "path to the firmware image (.bin)")
	quiet := flag.Bool("q", false, "print only the signature")
	flag.Parse()

	if *keyPath == "" || *version == "" || *filePath == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*keyPath, *version, *filePath, *quiet); err != nil {
		fmt.Fprintln(os.Stderr, "firmware-sign:", err)
		os.Exit(1)
	}
}

func run(keyPath, version, filePath string, quiet bool) error {
	if !util.IsValidVersion(version) {
		return fmt.Errorf("invalid version %q (expected MAJOR.MINOR.PATCH)", version)
	}
	key, err := util.LoadFirmwareSigningKey(keyPath)
	if err != nil {
		return err
	}

	file, err := os.Open(filePath) //nolint:gosec // the operator names the image to sign on the command line
	if err != nil {
		return err
	}
	defer file.Close()

	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return err
	}
	sum := hex.EncodeToString(hash.Sum(nil))

	signature, err := util.SignFirmwareManifest(key, version, sum, size)
	if err != nil {
		return err
	}

	if quiet {
		fmt.Println(signature)
		return nil
	}
	fmt.Printf("version:   %s\nsize:      %d bytes\nsha256:    %s\nsignature: %s\n", version, size, sum, signature)
	return nil
}
