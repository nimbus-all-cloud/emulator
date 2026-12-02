/**
 * Custom `nx release version` generator for the standalone Nimbus Emulator repository.
 */
import { join } from 'node:path';

const ROOT_VERSION_PATH = 'VERSION';
const MARKER = '.nx/.version-bump';

function bump(current, specifier) {
  const [M, m, p] = current.split('.').map(Number);
  if (specifier === 'major') return `${M + 1}.0.0`;
  if (specifier === 'minor') return `${M}.${m + 1}.0`;
  return `${M}.${m}.${p + 1}`;
}

function readText(tree, path) {
  const buf = tree.read(path);
  return buf ? buf.toString() : null;
}

function applySurface(tree, path, matcher, replacement) {
  const content = readText(tree, path);
  if (content === null) return;
  const next = content.replace(new RegExp(matcher, 'gm'), replacement);
  if (next !== content) tree.write(path, next);
}

export default async function releaseVersion(tree, schema) {
  const projectName = schema.projectName;
  if (projectName && projectName !== 'emulator') {
    return;
  }
  if (tree.exists(MARKER)) {
    return;
  }
  tree.write(MARKER, '');

  const current =
    readText(tree, ROOT_VERSION_PATH)?.trim() ||
    readText(tree, join(schema.projectRoot ?? '.', 'VERSION'))?.trim();
  if (!current) {
    throw new Error('cannot resolve the current Nimbus version');
  }

  const specifier =
    typeof schema.specifier === 'string' ? schema.specifier : 'patch';
  const next = bump(current, specifier);
  const oldEsc = current.replaceAll('.', '\\.');

  // 1. Version file.
  tree.write('VERSION', `${next}\n`);

  // 2. Package version fields.
  applySurface(tree, 'dashboard/package.json', `"version": "${oldEsc}",`, `"version": "${next}",`);
  applySurface(tree, 'package.json', `"version": "${oldEsc}",`, `"version": "${next}",`);

  // 3. Go binary default version constant.
  applySurface(tree, 'pkg/version/version.go', `var Current = "${oldEsc}"`, `var Current = "${next}"`);

  // 4. OpenAPI top-level version declaration.
  applySurface(tree, 'api/openapi.yaml', `^  version: "${oldEsc}"$`, `  version: "${next}"`);

  // 5. Helm chart version and appVersion.
  applySurface(tree, 'deploy/helm/nimbus/Chart.yaml', `^version: ${oldEsc}$`, `version: ${next}`);
  applySurface(tree, 'deploy/helm/nimbus/Chart.yaml', `^appVersion: ${oldEsc}$`, `appVersion: ${next}`);

  // 6. Image references across Compose, Kubernetes, and operator manifests.
  for (const path of ['compose.yaml', 'deploy/k8s/deployment.yaml', 'deploy/operator/manifests/operator.yaml']) {
    applySurface(tree, path, `ghcr\\.io\\/nimbus-all-cloud\\/emulator:${oldEsc}`, `ghcr.io/nimbus-all-cloud/emulator:${next}`);
  }
  applySurface(tree, 'deploy/operator/manifests/operator.yaml', `ghcr\\.io\\/nimbus-all-cloud\\/operator:${oldEsc}`, `ghcr.io/nimbus-all-cloud/operator:${next}`);
}
