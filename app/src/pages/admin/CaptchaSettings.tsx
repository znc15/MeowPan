import { useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import type { AdminCaptchaConfig, CaptchaProvider } from '../../lib/api';
import { useApp } from '../../lib/store';
import Select from '../../components/ui/Select';
import { admin, type useResource } from './data';
import { Editor, Field, Input } from './forms';
import { Badge, Resource } from './ui';
import { settingsError } from './settingsFeedback';
import { isEnglish } from './adminTheme';

const PROVIDER_LABELS = (en: boolean): Record<CaptchaProvider, string> => ({
  none: en ? 'Disabled' : '关闭',
  turnstile: 'Cloudflare Turnstile',
  geetest: en ? 'GeeTest v4' : '极验 GeeTest v4',
  recaptcha: 'Google reCAPTCHA v2',
  recaptcha_v3: 'Google reCAPTCHA v3',
  hcaptcha: 'hCaptcha',
});

export function CaptchaSettingsCard({
  source,
}: {
  source: ReturnType<typeof useResource<AdminCaptchaConfig>>;
}) {
  const en = isEnglish(useApp().state.locale);
  const providers = PROVIDER_LABELS(en);
  const data = source.data;
  const active = Boolean(
    data && data.provider !== 'none' && data.site_key && data.secret_configured,
  );
  return (
    <section className="adm-panel adm-box" data-captcha-settings>
      <div className="captcha-settings-head">
        <div className="captcha-settings-title">
          <span className="captcha-settings-icon" aria-hidden="true">
            <ShieldCheck size={18} />
          </span>
          <h2>{en ? 'Human verification (CAPTCHA)' : '人机验证'}</h2>
        </div>
        {data ? (
          active ? (
            <Badge tone="success">{providers[data.provider]}</Badge>
          ) : (
            <span className="adm-badge captcha-disabled-badge">
              {data.provider === 'none'
                ? en
                  ? 'Disabled'
                  : '已关闭'
                : en
                  ? 'Incomplete'
                  : '待完善'}
            </span>
          )
        ) : null}
      </div>
      <Resource source={source} keepPrevious>
        {(config) => (
          <CaptchaForm
            key={[
              config.provider,
              config.site_key ?? '',
              String(config.secret_configured),
              String(config.scenes?.login),
              String(config.scenes?.register),
              String(config.scenes?.password_reset),
              String(config.recaptcha_cn),
              String(config.recaptcha_min_score ?? 0.5),
            ].join('|')}
            config={config}
            reload={source.reload}
          />
        )}
      </Resource>
    </section>
  );
}

function CaptchaForm({ config, reload }: { config: AdminCaptchaConfig; reload: () => void }) {
  const { state, refreshBootstrap } = useApp();
  const en = isEnglish(state.locale);
  const providers = PROVIDER_LABELS(en);
  const [provider, setProvider] = useState<CaptchaProvider>(config.provider || 'none');
  const [siteKey, setSiteKey] = useState(config.site_key ?? '');
  const [secret, setSecret] = useState('');
  const [loginScene, setLoginScene] = useState(config.scenes?.login ?? false);
  const [registerScene, setRegisterScene] = useState(config.scenes?.register ?? false);
  const [resetScene, setResetScene] = useState(config.scenes?.password_reset ?? false);
  const [recaptchaCN, setRecaptchaCN] = useState(config.recaptcha_cn ?? false);
  const [minScore, setMinScore] = useState(String(config.recaptcha_min_score ?? 0.5));

  const enabled = provider !== 'none';
  const isGeetest = provider === 'geetest';
  const isRecaptcha = provider === 'recaptcha' || provider === 'recaptcha_v3';
  const isRecaptchaV3 = provider === 'recaptcha_v3';
  const sameProvider = provider === config.provider;
  const keepExistingSecret = Boolean(config.secret_configured && sameProvider);

  const handleProviderChange = (nextRaw: string) => {
    const next = nextRaw as CaptchaProvider;
    setProvider(next);
    setSecret('');
    if (next === config.provider) {
      setSiteKey(config.site_key ?? '');
    } else if (next === 'none') {
      setSiteKey('');
    } else {
      setSiteKey('');
    }
  };

  return (
    <Editor
      submit={en ? 'Save CAPTCHA settings' : '保存人机验证设置'}
      message={en ? 'CAPTCHA settings saved' : '人机验证设置已保存'}
      done={reload}
      save={async () => {
        const parsedScore = Number(minScore);
        const body = enabled
          ? {
              provider,
              site_key: siteKey.trim(),
              secret: secret.trim() || undefined,
              scenes: {
                login: loginScene,
                register: registerScene,
                password_reset: resetScene,
              },
              recaptcha_cn: isRecaptcha ? recaptchaCN : false,
              recaptcha_min_score: isRecaptchaV3
                ? Number.isFinite(parsedScore)
                  ? parsedScore
                  : 0.5
                : undefined,
            }
          : {
              provider: 'none' as const,
              site_key: '',
              secret: '',
              scenes: {
                login: false,
                register: false,
                password_reset: false,
              },
              recaptcha_cn: false,
              recaptcha_min_score: 0.5,
            };
        await admin.updateCaptcha(body).catch(settingsError(en));
        await refreshBootstrap();
      }}
    >
      <Field name="provider" label={en ? 'Verification platform' : '验证平台'} wide>
        <Select
          name="provider"
          label={en ? 'Verification platform' : '验证平台'}
          value={provider}
          options={providers}
          onChange={handleProviderChange}
        />
      </Field>

      {enabled && (
        <>
          <Input
            name="site_key"
            label={isGeetest ? 'Captcha ID' : 'Site Key'}
            required
            autoComplete="off"
            value={siteKey}
            onChange={(e) => setSiteKey(e.target.value)}
            placeholder={isGeetest ? 'Captcha ID' : 'Site Key'}
          />
          <Input
            name="secret"
            type="password"
            autoComplete="new-password"
            label={
              (isGeetest ? 'Captcha Key' : 'Secret Key') +
              (keepExistingSecret ? (en ? ' (configured)' : '（已配置）') : '')
            }
            required={!keepExistingSecret}
            value={secret}
            onChange={(e) => setSecret(e.target.value)}
            placeholder={keepExistingSecret ? (en ? 'Keep existing secret' : '保留现有密钥') : ''}
          />

          <div className="wide captcha-scenes-block mp-hairline-t">
            <span className="captcha-scenes-label">{en ? 'Protected scenes' : '启用场景'}</span>
            <div className="captcha-scenes-grid">
              <label className="adm-check">
                <input
                  type="checkbox"
                  name="scene_login"
                  className="md-switch"
                  checked={loginScene}
                  onChange={(e) => setLoginScene(e.target.checked)}
                />
                {en ? 'Sign-in verification' : '登录验证'}
              </label>
              <label className="adm-check">
                <input
                  type="checkbox"
                  name="scene_register"
                  className="md-switch"
                  checked={registerScene}
                  onChange={(e) => setRegisterScene(e.target.checked)}
                />
                {en ? 'Registration verification' : '注册验证'}
              </label>
              <label className="adm-check">
                <input
                  type="checkbox"
                  name="scene_password_reset"
                  className="md-switch"
                  checked={resetScene}
                  onChange={(e) => setResetScene(e.target.checked)}
                />
                {en ? 'Password reset verification' : '找回密码验证'}
              </label>
            </div>
          </div>

          {isRecaptcha && (
            <label className="adm-check wide">
              <input
                type="checkbox"
                name="recaptcha_cn"
                className="md-switch"
                checked={recaptchaCN}
                onChange={(e) => setRecaptchaCN(e.target.checked)}
              />
              {en ? 'Use China mirror (recaptcha.net)' : '使用国内镜像 (recaptcha.net)'}
            </label>
          )}

          {isRecaptchaV3 && (
            <Input
              name="recaptcha_min_score"
              type="number"
              min={0.1}
              max={0.9}
              step={0.1}
              required
              label={en ? 'Minimum pass score (0.1 to 0.9)' : '最低通过分数'}
              value={minScore}
              onChange={(e) => setMinScore(e.target.value)}
            />
          )}
        </>
      )}
    </Editor>
  );
}
