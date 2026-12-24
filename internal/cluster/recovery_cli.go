package cluster

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
)

func writeNew(path string, raw []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}
func readJSON(path string, value any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(value)
}

// Only node commands open SQLite. Owner commands work with offline files.
func RecoveryCLI(args []string) error {
	const usage = "vpnpanel recovery\n  owner: keygen | inspect | sign | pin\n  node:  configure | list | export | target | apply-pin | restore"
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	switch args[0] {
	case "configure", "list", "export", "target", "apply-pin", "restore":
		return nodeRecovery(args[0], args[1:])
	case "keygen", "inspect", "sign", "pin":
	default:
		return fmt.Errorf("unknown recovery command %q\n%s", args[0], usage)
	}
	flags := flag.NewFlagSet("recovery "+args[0], flag.ContinueOnError)
	var secret, previous, public, dump, target, id, output string
	if args[0] != "inspect" {
		flags.StringVar(&secret, "key", "owner.key", "private owner file")
	}
	switch args[0] {
	case "keygen":
		flags.StringVar(&previous, "previous", "", "previous private key for rotation")
		flags.StringVar(&public, "public", "owner.public", "public registration file")
	case "inspect":
		flags.StringVar(&dump, "dump", "panel.vpn", "signed gzip archive")
	case "sign":
		flags.StringVar(&target, "target", "target.json", "public recovery request")
		flags.StringVar(&output, "out", "approval.json", "signed appointment")
	case "pin":
		flags.StringVar(&id, "id", "", "archive ID to pin")
		flags.StringVar(&output, "out", "archive.pin", "signed pin request")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	var key Secret
	if args[0] == "keygen" {
		if secret == public {
			return errors.New("укажите разные файлы ключей")
		}
		if _, err := os.Lstat(public); !os.IsNotExist(err) {
			return fmt.Errorf("нужен новый путь для %q", public)
		}
		key, err := generate()
		if err != nil {
			return err
		}
		owner, err := key.owner()
		if err != nil {
			return err
		}
		if previous != "" {
			var old Secret
			if err = readJSON(previous, &old); err != nil {
				return err
			}
			sign, err := old.signer()
			if err != nil {
				return err
			}
			owner.Authorization = ed25519.Sign(sign, owner.rotation())
		}
		if err = writeNew(secret, serial(key)); err != nil {
			return err
		}
		if err = writeNew(public, serial(owner)); err != nil {
			return err
		}
		fmt.Printf("Храните %s офлайн. На головной сервер передайте только %s. Отпечаток %s\n", secret, public, owner.Fingerprint())
		return nil
	}
	if args[0] == "inspect" {
		raw, err := readArchive(dump)
		if err != nil {
			return err
		}
		d, err := readDump(raw)
		if err != nil {
			return err
		}
		return describeDump(d)
	}
	if err := readJSON(secret, &key); err != nil {
		return err
	}
	if args[0] == "sign" {
		var t Target
		if err := readJSON(target, &t); err != nil {
			return err
		}
		approved, err := signTarget(t, key)
		if err != nil {
			return err
		}
		showTarget(t)
		return writeNew(output, serial(approved))
	}
	if _, err := hex.DecodeString(id); err != nil || len(id) != 64 {
		return errors.New("укажите ID архива через -id")
	}
	sign, err := key.signer()
	if err != nil {
		return err
	}
	return writeNew(output, serial(Pin{id, ed25519.Sign(sign, []byte("vpnpanel/pin/v1/"+id))}))
}

func readArchive(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, archiveLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > archiveLimit {
		return nil, errors.New("архив больше 4 МиБ")
	}
	return raw, nil
}
func describeDump(d miniDump) error {
	var users []json.RawMessage
	if err := json.Unmarshal(d.Data["users"], &users); err != nil {
		return err
	}
	fmt.Printf("Кластер %s\nСнимок %s, пользователей %d, серверов %d\n", d.Protection.cluster(), time.Unix(d.Created, 0).UTC().Format(time.RFC3339), len(users), len(d.Peers))
	for _, p := range d.Peers {
		fmt.Printf("%q %q %q\n", p.ID, p.Name, p.URL)
	}
	return nil
}
func showTarget(t Target) {
	fmt.Printf("Узел %s\nОтпечаток ключа %s\nАрхив %q от %s\nИсключения %q\n", t.ID, hash(t.Public), t.Archive, time.Unix(t.Created, 0).UTC().Format(time.RFC3339), t.Exclude)
}
