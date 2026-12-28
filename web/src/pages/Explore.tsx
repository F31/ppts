import { useEffect, useState } from 'react';
import { Link } from '../router';
import { useI18n } from '../i18n';
import { listPublicWorks, type PublicWork, type PublicationKind } from '../api';
import { describeApiError } from '../apiError';
import { Icon } from '../components/Icon';

type Tab = Extract<PublicationKind, 'featured' | 'user'>;

// Explore 是公开作品广场：双 Tab（官方精选 / 用户作品）展示已批准作品。
// 匿名可读，未登录直接可见（V1.6 公开区核心增量）。
export function Explore() {
  const { t } = useI18n();
  const [tab, setTab] = useState<Tab>('featured');
  const [query, setQuery] = useState('');
  const [works, setWorks] = useState<PublicWork[]>([]);
  const [loading, setLoading] = useState(true);
  // A26：加载失败不能伪装成"暂无作品"，否则观众会以为广场是空的。
  const [error, setError] = useState('');
  // 失败态必须带修复入口：重试计数变化即重跑本 effect（与 Home/Library 的 reloadKey 同款）。
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    listPublicWorks({ kind: tab, limit: 24 })
      .then((page) => {
        if (!cancelled) setWorks(page.items);
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setWorks([]);
          setError(describeApiError(err, t('public.loadFailed'), t));
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [tab, t, reloadKey]);

  const visibleWorks = query.trim()
    ? works.filter((w) => `${w.title} ${w.summary ?? ''}`.toLowerCase().includes(query.trim().toLowerCase()))
    : works;

  return (
    <div className="explore explore-modern">
      <section className="explore-hero">
        <h1>{t('public.heroTitle')}</h1>
        <p>{t('public.heroSubtitle')}</p>
      </section>

      <div className="explore-toolbar">
      <div className="explore-tabs" role="tablist">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'featured'}
          className={`tab ${tab === 'featured' ? 'selected' : ''}`}
          onClick={() => setTab('featured')}
        >
          {t('public.tabFeatured')}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'user'}
          className={`tab ${tab === 'user' ? 'selected' : ''}`}
          onClick={() => setTab('user')}
        >
          {t('public.tabUser')}
        </button>
      </div>
        <label className="explore-search">
          <Icon name="search" size={15} />
          <input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t('public.searchPlaceholder')} aria-label={t('public.searchPlaceholder')} />
        </label>
      </div>

      {loading ? (
        <div className="explore-loading">{t('public.loading')}</div>
      ) : error ? (
        // A26：失败必须可见且带修复入口。此前 error 只被赋值、从未渲染，
        // 广场 5xx 时观众看到的是「暂无作品」——与"广场确实是空的"完全同貌。
        <div className="load-failure" role="alert">
          <p className="form-error">{error}</p>
          <button type="button" onClick={() => setReloadKey((key) => key + 1)}>
            {t('common.retry')}
          </button>
        </div>
      ) : visibleWorks.length === 0 ? (
        <div className="explore-empty">{t('public.empty')}</div>
      ) : (
        <div className="work-grid">
          {visibleWorks.map((w) => (
            <Link key={w.public_id ?? w.id} to={`/watch/${w.public_id ?? w.id}`} className="work-card">
              {w.cover_url ? (
                <img className="work-cover" src={w.cover_url} alt={w.title} loading="lazy" />
              ) : (
                <div className="work-cover placeholder"><Icon name="play" size={22} /><span>{t('public.noCover')}</span></div>
              )}
              <div className="work-meta">
                <span className="work-kind">{w.kind === 'featured' ? t('public.kindFeatured') : t('public.kindUser')}</span>
                <h3 className="work-title">{w.title}</h3>
                {w.summary ? <p className="work-summary">{w.summary}</p> : null}
              </div>
            </Link>
          ))}
        </div>
      )}
    </div>
  );
}
