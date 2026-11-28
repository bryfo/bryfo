#!/usr/bin/env node
/**
 * Sync curated model catalog from official @earendil-works/pi-ai npm package
 * into backend/internal/ai/catalog/pi_models.json (embedded via go:embed).
 *
 * Usage:
 *   node scripts/sync-pi-models.mjs                # downloads latest @earendil-works/pi-ai via npm pack into $TMPDIR
 *   node scripts/sync-pi-models.mjs /path/to/pi-ai # reads from an extracted local pi-ai directory
 */
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');
const outFile = path.join(repoRoot, 'backend/internal/ai/catalog/pi_models.json');

function resolvePiDir(argPath) {
  if (argPath) {
    return { dir: path.resolve(argPath), cleanup: () => {} };
  }
  const tmpBase = process.env.TMPDIR || path.join(os.homedir(), '.cache', 'agent-tmp');
  fs.mkdirSync(tmpBase, { recursive: true });
  const workDir = fs.mkdtempSync(path.join(tmpBase, 'bryfo-pi-sync-'));
  console.log(`Downloading @earendil-works/pi-ai into ${workDir} ...`);
  const tgzName = execFileSync('npm', ['pack', '@earendil-works/pi-ai@latest', '--silent'], {
    cwd: workDir,
    encoding: 'utf8',
  })
    .trim()
    .split('\n')
    .pop();
  if (!tgzName) {
    throw new Error('npm pack did not output tarball filename');
  }
  execFileSync('tar', ['-xzf', tgzName], { cwd: workDir });
  return {
    dir: path.join(workDir, 'package'),
    cleanup: () => fs.rmSync(workDir, { recursive: true, force: true }),
  };
}

function compactCompat(c) {
  if (!c || typeof c !== 'object') return undefined;
  const out = {};
  const map = {
    maxTokensField: 'max_tokens_field',
    supportsStore: 'supports_store',
    supportsDeveloperRole: 'supports_developer_role',
    supportsReasoningEffort: 'supports_reasoning_effort',
    supportsUsageInStreaming: 'supports_usage_in_streaming',
    supportsStrictMode: 'supports_strict_mode',
    requiresReasoningContentOnAssistantMessages: 'requires_reasoning_content_on_assistant_messages',
    requiresToolResultName: 'requires_tool_result_name',
    requiresAssistantAfterToolResult: 'requires_assistant_after_tool_result',
    thinkingFormat: 'thinking_format',
  };
  for (const [src, dst] of Object.entries(map)) {
    if (c[src] !== undefined) {
      out[dst] = c[src];
    }
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

function main() {
  const { dir, cleanup } = resolvePiDir(process.argv[2]);
  try {
    const pkg = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
    const dataDir = path.join(dir, 'dist/providers/data');
    if (!fs.existsSync(dataDir)) {
      throw new Error(`Missing data dir: ${dataDir}`);
    }

    const files = fs
      .readdirSync(dataDir)
      .filter((f) => f.endsWith('.json') && !f.startsWith('.'))
      .sort();

    const providers = {};
    let totalModels = 0;

    for (const file of files) {
      const providerKey = file.replace(/\.json$/, '');
      const raw = JSON.parse(fs.readFileSync(path.join(dataDir, file), 'utf8'));
      const seen = new Map();
      const baseUrls = new Set();

      // raw structure: { [apiName]: { [modelId]: ModelObject } }
      for (const [apiName, bucket] of Object.entries(raw)) {
        if (!bucket || typeof bucket !== 'object') continue;
        for (const [modelKey, m] of Object.entries(bucket)) {
          if (!m || typeof m !== 'object') continue;
          const id = m.id || modelKey;
          const baseUrl = typeof m.baseUrl === 'string' ? m.baseUrl.replace(/\/+$/, '') : '';
          if (baseUrl && !baseUrl.includes('{')) {
            baseUrls.add(baseUrl);
          }

          const entry = {
            id,
            name: m.name || id,
            provider: m.provider || providerKey,
            api: m.api || apiName,
            base_url: baseUrl || undefined,
            reasoning: Boolean(m.reasoning),
            input: Array.isArray(m.input) && m.input.length > 0 ? m.input : ['text'],
            context_window: typeof m.contextWindow === 'number' ? m.contextWindow : 0,
            max_tokens: typeof m.maxTokens === 'number' ? m.maxTokens : 0,
          };

          if (m.thinkingLevelMap && typeof m.thinkingLevelMap === 'object') {
            entry.thinking_level_map = m.thinkingLevelMap;
          }
          const compat = compactCompat(m.compat);
          if (compat) {
            entry.compat = compat;
          }

          // Prefer openai-completions entry if the same model ID exists under multiple APIs
          const prev = seen.get(id);
          if (!prev || (prev.api !== 'openai-completions' && entry.api === 'openai-completions')) {
            seen.set(id, entry);
          }
        }
      }

      const models = [...seen.values()].sort((a, b) => a.id.localeCompare(b.id));
      if (models.length === 0) continue;
      totalModels += models.length;
      providers[providerKey] = {
        base_urls: [...baseUrls].sort(),
        models,
      };
    }

    const catalog = {
      source: pkg.name || '@earendil-works/pi-ai',
      version: pkg.version || 'unknown',
      provider_count: Object.keys(providers).length,
      model_count: totalModels,
      providers,
    };

    fs.mkdirSync(path.dirname(outFile), { recursive: true });
    fs.writeFileSync(outFile, JSON.stringify(catalog));
    const sizeKB = (fs.statSync(outFile).size / 1024).toFixed(1);
    console.log(
      `Synced ${catalog.source}@${catalog.version}: ${catalog.provider_count} providers, ${catalog.model_count} models -> ${outFile} (${sizeKB} KB)`,
    );
  } finally {
    cleanup();
  }
}

main();
