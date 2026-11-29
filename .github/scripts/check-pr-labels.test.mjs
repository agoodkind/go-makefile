import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { missingApprovals } from './check-pr-labels.mjs';

const baselineLabel = 'allow-baseline-changes';
const makefileLabel = 'allow-makefile-changes';

function pullRequest(t, change) {
  const directory = mkdtempSync(join(tmpdir(), 'pr-labels-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));

  const git = (...args) => execFileSync('git', [
    '-c', 'user.name=PR labels test',
    '-c', 'user.email=pr-labels@example.com',
    ...args,
  ], {
    cwd: directory,
    env: { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null', GIT_CONFIG_NOSYSTEM: '1' },
    stdio: 'pipe',
  });
  const write = (path, contents) => {
    const file = join(directory, path);
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, contents);
  };
  const commit = message => {
    git('add', '--all');
    git('commit', '-m', message);
  };

  git('init', '--initial-branch=main');
  write('.deadcode-baseline.txt', 'baseline before deletion\n');
  write('staticcheck/.gocyclo-baseline.txt', 'baseline before edit\n');
  write('Makefile', 'all:\n');
  write('example.txt', 'example:\n');
  commit('Add original files');
  git('branch', 'pr');
  write('base-only.mk', 'base:\n');
  commit('Change the base branch');

  git('switch', 'pr');
  change({ directory, write });
  commit('Change the pull request');
  git('switch', 'main');
  git('merge', '--no-ff', '--no-edit', 'pr');
  return (...labels) => missingApprovals(directory, new Set(labels));
}

const baselineError = 'Add the allow-baseline-changes label to this PR. Files: ' +
  '".deadcode-baseline.txt", "staticcheck/.gocyclo-baseline.txt"';

function changeBaselines({ directory, write }) {
  rmSync(join(directory, '.deadcode-baseline.txt'));
  write('staticcheck/.gocyclo-baseline.txt', 'updated baseline\n');
}

const makefileError = 'Add the allow-makefile-changes label to this PR. Files: ' +
  '"GNUmakefile", "Makefile", "cmd/go-mk/testdata/new file.mk", "nested/makefile", "templates/Makefile.tmpl"';

function changeMakefiles({ directory, write }) {
  renameSync(join(directory, 'Makefile'), join(directory, 'old-makefile.txt'));
  mkdirSync(join(directory, 'cmd/go-mk/testdata'), { recursive: true });
  renameSync(join(directory, 'example.txt'), join(directory, 'cmd/go-mk/testdata/new file.mk'));
  write('GNUmakefile', 'all:\n');
  write('nested/makefile', 'all:\n');
  write('templates/Makefile.tmpl', 'all:\n');
}

test('unrelated PR changes and makefile changes on the base need neither label', t => {
  const check = pullRequest(t, ({ write }) => write('README.md', 'Example\n'));
  assert.deepEqual(check(), []);
});

test('baseline edits and deletions require the baseline label', t => {
  const check = pullRequest(t, changeBaselines);
  assert.deepEqual(check(), [baselineError]);
  assert.deepEqual(check(baselineLabel), []);
});

test('makefiles, templates, and both sides of renames require the makefile label', t => {
  const check = pullRequest(t, changeMakefiles);
  assert.deepEqual(check(), [makefileError]);
  assert.deepEqual(check(makefileLabel), []);
});

test('changes to both file groups require both labels', t => {
  const check = pullRequest(t, files => {
    changeBaselines(files);
    changeMakefiles(files);
  });
  assert.deepEqual(check(), [baselineError, makefileError]);
  assert.deepEqual(check(baselineLabel), [makefileError]);
  assert.deepEqual(check(makefileLabel), [baselineError]);
  assert.deepEqual(check(baselineLabel, makefileLabel), []);
});
