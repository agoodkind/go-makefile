import { execFileSync } from 'node:child_process';
import { posix } from 'node:path';

const makefileNames = new Set(['Makefile', 'makefile', 'GNUmakefile', 'Makefile.tmpl']);
const rules = [
  ['allow-baseline-changes', name => name.endsWith('-baseline.txt')],
  ['allow-makefile-changes', name => makefileNames.has(name) || name.endsWith('.mk')],
];

export function missingApprovals(directory, labels) {
  // GitHub checks out a merge commit with the base first and the PR head second.
  // Treat renames as deletions and additions to check both paths.
  const diff = execFileSync('git', ['diff', '--name-only', '--no-renames', '-z', 'HEAD^1...HEAD^2', '--'], {
    cwd: directory,
    encoding: 'utf8',
    maxBuffer: 16 * 1024 * 1024,
  });
  const paths = diff.split('\0').filter(Boolean);
  const missing = [];
  for (const [label, matches] of rules) {
    if (labels.has(label)) {
      continue;
    }
    const affected = paths.filter(path => matches(posix.basename(path)));
    if (affected.length > 0) {
      missing.push(`Add the ${label} label to this PR. Files: ${affected.map(path => JSON.stringify(path)).join(', ')}`);
    }
  }
  return missing;
}

function requiredEnv(name) {
  const value = process.env[name];
  if (!value) {
    throw new Error(`Set ${name} to run the PR label check.`);
  }
  return value;
}

async function main() {
  const ref = requiredEnv('GITHUB_REF');
  const match = /^refs\/pull\/(\d+)\/merge$/.exec(ref);
  if (!match) {
    throw new Error('Run the PR label check on a pull_request merge ref.');
  }
  const [, number] = match;
  const api = requiredEnv('GITHUB_API_URL');
  const repository = requiredEnv('GITHUB_REPOSITORY');
  const response = await fetch(`${api}/repos/${repository}/pulls/${number}`, {
    headers: {
      Accept: 'application/vnd.github+json',
      Authorization: `Bearer ${requiredEnv('GH_TOKEN')}`,
    },
    signal: AbortSignal.timeout(20_000),
  });
  if (!response.ok) {
    throw new Error(`GitHub returned HTTP ${response.status} while reading the labels for PR #${number}.`);
  }

  const pull = await response.json();
  const labels = new Set(pull.labels.map(label => label.name));
  const missing = missingApprovals(process.cwd(), labels);
  if (missing.length > 0) {
    console.error(missing.join('\n'));
    process.exitCode = 1;
  }
}

if (import.meta.main) {
  try {
    await main();
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
