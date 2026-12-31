package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/yetone/alma/desktop-native/internal/nupdate"
)

func (p *packer) macName() string {
	if p.community {
		return "Alma Community"
	}
	return "Alma"
}

func (p *packer) configureCommunity() error {
	if p.goos != "darwin" || p.goarch != "arm64" || p.identity != "" || notaryArgs() != nil {
		return errors.New("community builds require darwin/arm64 without a signing identity or notary credentials")
	}
	if p.gb1PostHogEnv() != nil || os.Getenv("MYGO_LDFLAGS") != "" {
		return errors.New("community builds do not accept analytics or custom linker flags")
	}
	base, err := repoVersion(p.repo)
	if err != nil {
		return err
	}
	if !regexp.MustCompile("^" + regexp.QuoteMeta(base) + `\.[1-9][0-9]*$`).MatchString(p.version) {
		return fmt.Errorf("expected -version %s.N with a positive build number", base)
	}
	p.feedURL, p.channel = nupdate.CommunityURL, "latest"
	p.rebuildServer = true
	return os.Setenv("ALMA_COMMUNITY_VERSION", p.version)
}

// Copy notices before MyGo seals the app. Fail if a dependency lost its notice.
func (p *packer) communityLicenses(res, node string) error {
	dst := filepath.Join(res, "Licenses")
	if err := copyTree(filepath.Join(p.repo, "scripts/community/licenses"), dst); err != nil {
		return err
	}
	for name, src := range map[string]string{
		"Alma":              "LICENSE",
		"MyGo":              "desktop-native/third_party/mygo/LICENSE",
		"Devicons":          "desktop-native/internal/app/devicons/LICENSE",
		"Twemoji":           "desktop-native/internal/app/pol_twemoji/LICENSE",
		"Twemoji-graphics":  "desktop-native/internal/app/pol_twemoji/LICENSE-GRAPHICS",
		"ICU":               "desktop-native/internal/app/z6w_cjdict_LICENSE.txt",
		"jieba":             "server-go/internal/jieba/data/LICENSE",
		"sqlite":            "server-go/third_party/go-sqlite3/LICENSE",
		"elkjs":             "node_modules/elkjs/LICENSE.md",
		"mermaid":           "node_modules/mermaid/LICENSE",
		"mammoth":           "node_modules/mammoth/LICENSE",
		"entities":          "node_modules/entities/LICENSE",
		"beautiful-mermaid": "node_modules/beautiful-mermaid/LICENSE",
		"PDF.js":            "node_modules/pdfjs-dist/LICENSE",
		"sources":           "scripts/community/SOURCES.md",
	} {
		if err := copyFile(filepath.Join(p.repo, src), filepath.Join(dst, name+".txt"), 0644); err != nil {
			return err
		}
	}
	return copyFile(filepath.Join(filepath.Dir(node), "../LICENSE"), filepath.Join(dst, "Node.txt"), 0644)
}
