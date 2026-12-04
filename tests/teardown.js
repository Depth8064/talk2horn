import { rm } from 'node:fs/promises';

export default async function teardown(config) {
  await rm(config.metadata.dataDirectory, { recursive: true, force: true });
}
