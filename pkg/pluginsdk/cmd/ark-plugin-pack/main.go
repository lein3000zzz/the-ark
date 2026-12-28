// Command ark-plugin-pack packs a plugin into a bundle that The Ark installs:
//
//	ark-plugin-pack -manifest ark-plugin.json -binary build/my-plugin -out my-plugin.tar.gz
//
// It fills in the SHA-256 of the program, and with -signature the text of its minisign signature.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/lein3000zzz/the-ark/pkg/pluginsdk/bundle"
)

const filePermission = 0o644

func main() {
	manifest := flag.String("manifest", bundle.ManifestName, "the ark-plugin.json of the plugin")
	binary := flag.String("binary", "", "the program, built for the system that The Ark runs on")
	signature := flag.String("signature", "", "a file with a minisign signature of the program, if there is one")
	out := flag.String("out", "", "the bundle to write, such as my-plugin.tar.gz")

	flag.Parse()

	if err := pack(*manifest, *binary, *signature, *out); err != nil {
		fmt.Fprintln(os.Stderr, "ark-plugin-pack:", err)
		os.Exit(1)
	}
}

func pack(manifestPath, binaryPath, signaturePath, out string) error {
	if binaryPath == "" || out == "" {
		return errors.New("-binary and -out are needed")
	}

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}

	manifest, err := bundle.ReadManifest(raw)
	if err != nil {
		return err
	}

	program, err := os.ReadFile(binaryPath)
	if err != nil {
		return err
	}

	if signaturePath != "" {
		text, err := os.ReadFile(signaturePath)
		if err != nil {
			return err
		}

		manifest.Signature = string(text)
	}

	var packed bytes.Buffer
	if err := bundle.Write(&packed, manifest, program); err != nil {
		return err
	}

	return os.WriteFile(out, packed.Bytes(), filePermission)
}
