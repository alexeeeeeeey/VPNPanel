package cluster

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"vpnpanel/internal/store"
)

func recoveryDSN(path string) string {
	// Keep the drive letter in the path (file:C:/...), not the URI authority.
	u := url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path), RawQuery: "mode=rw"}
	return u.String()
}

func nodeRecovery(command string, args []string) error {
	flags := flag.NewFlagSet("recovery "+command, flag.ContinueOnError)
	dbPath := flags.String("db", "/var/lib/vpnpanel/panel.db", "existing panel database")
	var file, id, dump, exclude string
	switch command {
	case "configure":
		flags.StringVar(&file, "public", "owner.public", "public owner registration")
	case "export":
		flags.StringVar(&id, "id", "latest", "archive ID or latest")
		flags.StringVar(&file, "out", "panel.vpn", "new archive file")
	case "target":
		flags.StringVar(&file, "out", "target.json", "new public recovery request")
		flags.StringVar(&id, "id", "", "local archive ID (default latest)")
		flags.StringVar(&dump, "dump", "", "archive from another node")
		flags.StringVar(&exclude, "exclude", "", "comma-separated UUIDs of untrusted peers")
	case "apply-pin":
		flags.StringVar(&file, "in", "archive.pin", "signed pin request")
	case "restore":
		flags.StringVar(&file, "in", "approval.json", "signed recovery approval")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	path, err := filepath.Abs(*dbPath)
	if err != nil {
		return err
	}
	// Never initialize a fresh panel when the operator mistypes the DB path.
	db, err := sql.Open("sqlite", recoveryDSN(path))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err = db.Ping(); err != nil {
		return fmt.Errorf("не удалось открыть базу %s: %w", path, err)
	}
	if command == "configure" || command == "restore" {
		// Hold SQLite's exclusive lock across role checks and the entire change.
		if _, err = db.Exec("PRAGMA secure_delete=ON; PRAGMA locking_mode=EXCLUSIVE; BEGIN EXCLUSIVE; COMMIT"); err != nil {
			return fmt.Errorf("нужен исключительный доступ к базе, остановите vpnpanel: %w", err)
		}
	}
	s := &store.Store{DB: db}
	switch command {
	case "list":
		return listRecovery(s)
	case "configure":
		var owner Owner
		if err = readJSON(file, &owner); err != nil {
			return err
		}
		if err = Configure(s, owner); err != nil {
			return err
		}
		fmt.Println("Отпечаток ключа владельца", owner.Fingerprint())
	case "export", "target":
		if _, err = os.Lstat(file); !os.IsNotExist(err) {
			return fmt.Errorf("нужен новый путь для %q", file)
		}
		var raw []byte
		if dump != "" {
			if id != "" {
				return errors.New("укажите только -id или -dump")
			}
			raw, err = readArchive(dump)
		} else if id == "" || id == "latest" {
			err = db.QueryRow("SELECT body FROM archives ORDER BY received DESC LIMIT 1").Scan(&raw)
		} else {
			err = db.QueryRow("SELECT body FROM archives WHERE id=?", id).Scan(&raw)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("архив не найден")
		}
		if err != nil {
			return err
		}
		if command == "export" {
			return writeNew(file, raw)
		}
		var removed []string
		if exclude != "" {
			removed = strings.Split(exclude, ",")
		}
		target, err := RecoveryTarget(s, raw, removed)
		if err != nil {
			return err
		}
		if err = writeNew(file, serial(target)); err != nil {
			return err
		}
		showTarget(target)
	case "apply-pin":
		var pin Pin
		if err = readJSON(file, &pin); err != nil {
			return err
		}
		return PinArchive(s, pin)
	case "restore":
		var approved Reset
		if err = readJSON(file, &approved); err != nil {
			return err
		}
		if err = Restore(context.Background(), s, approved); err != nil {
			return err
		}
		fmt.Println("Управление восстановлено. Запустите службу vpnpanel.")
	}
	return nil
}

func listRecovery(s *store.Store) error {
	state, err := Load(s.DB)
	if err != nil {
		return err
	}
	self, err := s.Identity()
	if err != nil {
		return err
	}
	archives, err := Archives(s.DB)
	if err != nil {
		return err
	}
	fmt.Printf("Узел %s (%s)\n", self.ID, state.Role)
	if len(state.Protection.Owners) > 0 {
		fmt.Println("Отпечаток ключа владельца", state.Protection.last().Fingerprint())
	} else {
		fmt.Println("Ключ владельца не настроен")
	}
	if state.Role == "leader" && len(state.Protection.Owners) > 0 {
		var total, copies int
		var issue string
		err = s.DB.QueryRow(`SELECT count(*), count(CASE WHEN json_extract(metrics,'$.archive')=(SELECT archive FROM archive_source) THEN 1 END),
			coalesce((SELECT issue FROM archive_status),'') FROM panel_nodes LEFT JOIN node_sync USING(id)`).Scan(&total, &copies, &issue)
		if err != nil {
			return err
		}
		fmt.Printf("Последнюю копию подтвердили %d из %d узлов\n", copies, total)
		if issue != "" {
			fmt.Println("Ошибка создания копии", issue)
		}
	}
	fmt.Printf("Копий на узле %d\n", len(archives))
	for _, a := range archives {
		until := "минимум до " + time.Unix(a.Expires, 0).UTC().Format(time.RFC3339)
		if a.Pinned {
			until = "бессрочно"
		}
		fmt.Printf("%s  %s  %d байт  %s\n", a.ID, time.Unix(a.Received, 0).UTC().Format(time.RFC3339), a.Size, until)
	}
	return nil
}
