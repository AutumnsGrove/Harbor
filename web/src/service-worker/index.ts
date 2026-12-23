/// <reference no-default-lib="true" />
/// <reference lib="esnext" />
/// <reference lib="webworker" />

// The shell-caching worker (homelab rule 2.16, Harbor issue #115). All of it is the house package: the
// precache list, the cache-first fetch decision, the kept previous build, the cache reads that pass
// `ignoreVary` (the server says `Vary: Accept-Encoding` on the shell) and the install/activate/fetch wiring
// live in `@autumnsgrove/shell`. What stays here is the one thing that is Harbor's own — the kit 3 imports
// that hand over this build's file lists and its digest.

import { version } from '$app/env';
import { assets, immutable } from '$app/manifest';
import { shellWorker } from '@autumnsgrove/shell';
import { policy } from '../lib/shell.ts';

shellWorker({ ...policy, version, immutable, assets });
