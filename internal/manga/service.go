package manga

import (
	"context"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/clashproxy"
)

// Service bundles the extensible source Registry, Clash fastest-node selector, and offline DownloadManager.
type Service struct {
	Registry   *Registry
	Proxy      *clashproxy.Selector
	Downloads  *DownloadManager
	Translator *TitleTranslator
	DataDir    string
	RecordDB   bool
}

func NewService(dataDir string, proxy *clashproxy.Selector, registry *Registry, downloads *DownloadManager, recordDB bool) *Service {
	return &Service{
		Registry:  registry,
		Proxy:     proxy,
		Downloads: downloads,
		DataDir:   dataDir,
		RecordDB:  recordDB,
	}
}

func (s *Service) Start(ctx context.Context) {
	if s.Proxy != nil {
		s.Proxy.Start(ctx)
	}
}
