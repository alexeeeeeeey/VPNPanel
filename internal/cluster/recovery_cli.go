package cluster

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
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
	const usage = "vpnpanel recovery\n  owner: keygen | inspect | prepare | pin\n  node:  configure | list | export | target | apply-pin | restore"
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	switch args[0] {
	case "configure", "list", "export", "target", "apply-pin", "restore":
		return nodeRecovery(args[0], args[1:])
	case "keygen", "inspect", "prepare", "pin":
	default:
		return fmt.Errorf("unknown recovery command %q\n%s", args[0], usage)
	}
	flags := flag.NewFlagSet("recovery "+args[0], flag.ContinueOnError)
	secret := flags.String("key", "owner.key", "private owner file")
	previous := flags.String("previous", "", "previous private key for rotation")
	public := flags.String("public", "owner.public", "public registration file")
	dump := flags.String("dump", "", "encrypted archive")
	target := flags.String("target", "target.json", "destination public file")
	exclude := flags.String("exclude", "", "comma-separated UUIDs of untrusted peers")
	current := flags.String("current", "", "current signing key if archive predates rotation")
	output := flags.String("out", "", "output file")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	var key Secret
	if args[0] == "keygen" {
		if *secret == *public {
			return errors.New("укажите разные файлы ключей")
		}
		if _, err := os.Lstat(*public); !os.IsNotExist(err) {
			return fmt.Errorf("нужен новый путь для %q", *public)
		}
		key, err := generate()
		if err != nil {
			return err
		}
		owner, err := key.owner()
		if err != nil {
			return err
		}
		if *previous != "" {
			var old Secret
			if err = readJSON(*previous, &old); err != nil {
				return err
			}
			sign, err := old.signer()
			if err != nil {
				return err
			}
			owner.Authorization = ed25519.Sign(sign, owner.rotation())
		}
		if err = writeNew(*secret, serial(key)); err != nil {
			return err
		}
		if err = writeNew(*public, serial(owner)); err != nil {
			return err
		}
		fmt.Printf("Храните %s офлайн. На головной сервер передайте только %s. Отпечаток %s\n", *secret, *public, owner.Fingerprint())
		return nil
	}
	if err := readJSON(*secret, &key); err != nil {
		return err
	}
	f, err := os.Open(*dump)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, archiveLimit+1))
	if err != nil || len(raw) > archiveLimit {
		return errInvalidRecovery
	}
	d, err := decryptDump(key, raw)
	if err != nil {
		return err
	}
	var users []json.RawMessage
	if err = json.Unmarshal(d.Data["users"], &users); err != nil {
		return err
	}
	fmt.Printf("Кластер %s\nСнимок %s, пользователей %d, серверов %d\n", d.Protection.cluster(), time.Unix(d.Created, 0).UTC().Format(time.RFC3339), len(users), len(d.Peers))
	for _, p := range d.Peers {
		fmt.Printf("%q %q %q\n", p.ID, p.Name, p.URL)
	}
	if *current != "" {
		if err = readJSON(*current, &key); err != nil {
			return err
		}
	}
	switch args[0] {
	case "inspect":
		return nil
	case "pin":
		if *output == "" {
			*output = "archive.pin"
		}
		sign, err := key.signer()
		if err != nil {
			return err
		}
		id := hash(raw)
		return writeNew(*output, serial(Pin{id, ed25519.Sign(sign, []byte("vpnpanel/pin/v1/"+id))}))
	case "prepare":
		if *output == "" {
			*output = "restore.vpn"
		}
		var t Target
		if err = readJSON(*target, &t); err != nil {
			return err
		}
		removed := map[string]bool{}
		if *exclude != "" {
			for _, id := range strings.Split(*exclude, ",") {
				for _, p := range d.Peers {
					if p.ID == id {
						removed[id] = true
					}
				}
				if !removed[id] {
					return fmt.Errorf("неизвестный UUID %q", id)
				}
			}
		}
		cipher, err := prepare(d, t, key, removed)
		if err != nil {
			return err
		}
		if len(cipher) > Limit {
			return errors.New("пакет восстановления больше 8 МиБ")
		}
		fmt.Printf("Получатель %q, исключено серверов %d\n", t.ID, len(removed))
		return writeNew(*output, cipher)
	default:
		return errors.New("unknown recovery command")
	}
}
