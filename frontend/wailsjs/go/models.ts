export namespace clipimg {

	export class SavedImage {
	    winPath: string;
	    wslPath: string;
	    size: number;

	    static createFrom(source: any = {}) {
	        return new SavedImage(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.winPath = source["winPath"];
	        this.wslPath = source["wslPath"];
	        this.size = source["size"];
	    }
	}

}

export namespace history {

	export class Record {
	    key: string;
	    convId: string;
	    name: string;
	    nameSource?: string;
	    autoTitleCount?: number;
	    color: string;
	    dir: string;
	    terminal?: string;
	    paneId: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    closedAt: any;

	    static createFrom(source: any = {}) {
	        return new Record(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.convId = source["convId"];
	        this.name = source["name"];
	        this.nameSource = source["nameSource"];
	        this.autoTitleCount = source["autoTitleCount"];
	        this.color = source["color"];
	        this.dir = source["dir"];
	        this.terminal = source["terminal"];
	        this.paneId = source["paneId"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.closedAt = this.convertValues(source["closedAt"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace main {

	export class ChangeDirResult {
	    pane: pane.Info;
	    changed: boolean;

	    static createFrom(source: any = {}) {
	        return new ChangeDirResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pane = this.convertValues(source["pane"], pane.Info);
	        this.changed = source["changed"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class GitWorktreeItem {
	    path: string;
	    gitDir: string;
	    branch: string;
	    isMain: boolean;
	    isStartup: boolean;
	    active: boolean;

	    static createFrom(source: any = {}) {
	        return new GitWorktreeItem(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.gitDir = source["gitDir"];
	        this.branch = source["branch"];
	        this.isMain = source["isMain"];
	        this.isStartup = source["isStartup"];
	        this.active = source["active"];
	    }
	}
	export class GitWorktreeList {
	    mode: string;
	    activeGitDir: string;
	    startupGitDir: string;
	    canAuto: boolean;
	    items: GitWorktreeItem[];

	    static createFrom(source: any = {}) {
	        return new GitWorktreeList(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.activeGitDir = source["activeGitDir"];
	        this.startupGitDir = source["startupGitDir"];
	        this.canAuto = source["canAuto"];
	        this.items = this.convertValues(source["items"], GitWorktreeItem);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class RestoreResult {
	    pane: pane.Info;
	    focusExisting: boolean;

	    static createFrom(source: any = {}) {
	        return new RestoreResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pane = this.convertValues(source["pane"], pane.Info);
	        this.focusExisting = source["focusExisting"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ResumeResult {
	    pane: pane.Info;
	    alreadyRunning: boolean;

	    static createFrom(source: any = {}) {
	        return new ResumeResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pane = this.convertValues(source["pane"], pane.Info);
	        this.alreadyRunning = source["alreadyRunning"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TerminalConfig {
	    defaultMode: string;
	    backends: terminal.BackendInfo[];

	    static createFrom(source: any = {}) {
	        return new TerminalConfig(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.defaultMode = source["defaultMode"];
	        this.backends = this.convertValues(source["backends"], terminal.BackendInfo);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class UpdateMeta {
	    version: string;
	    commit: string;
	    buildTime: string;
	    keyConfigured: boolean;
	    keyIds: string[];
	    proxy: string;
	    skippedVersion: string;
	    releasesUrl: string;

	    static createFrom(source: any = {}) {
	        return new UpdateMeta(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.commit = source["commit"];
	        this.buildTime = source["buildTime"];
	        this.keyConfigured = source["keyConfigured"];
	        this.keyIds = source["keyIds"];
	        this.proxy = source["proxy"];
	        this.skippedVersion = source["skippedVersion"];
	        this.releasesUrl = source["releasesUrl"];
	    }
	}
	export class UpdateStatus {
	    currentVersion: string;
	    latestVersion: string;
	    available: boolean;
	    skipped: boolean;
	    staged: boolean;
	    notes: string;
	    releaseUrl: string;
	    readOnlyDir?: boolean;

	    static createFrom(source: any = {}) {
	        return new UpdateStatus(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.currentVersion = source["currentVersion"];
	        this.latestVersion = source["latestVersion"];
	        this.available = source["available"];
	        this.skipped = source["skipped"];
	        this.staged = source["staged"];
	        this.notes = source["notes"];
	        this.releaseUrl = source["releaseUrl"];
	        this.readOnlyDir = source["readOnlyDir"];
	    }
	}

}

export namespace pane {

	export class Info {
	    id: string;
	    name: string;
	    color: string;
	    dir: string;
	    convId: string;
	    mode: string;
	    terminal: string;
	    permissionPolicy?: string;

	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.color = source["color"];
	        this.dir = source["dir"];
	        this.convId = source["convId"];
	        this.mode = source["mode"];
	        this.terminal = source["terminal"];
	        this.permissionPolicy = source["permissionPolicy"];
	    }
	}
	export class PermissionPolicyResult {
	    policy: string;
	    restarted: boolean;

	    static createFrom(source: any = {}) {
	        return new PermissionPolicyResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.policy = source["policy"];
	        this.restarted = source["restarted"];
	    }
	}

}

export namespace state {

	export class FileOpenRule {
	    ext: string;
	    mode: string;

	    static createFrom(source: any = {}) {
	        return new FileOpenRule(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ext = source["ext"];
	        this.mode = source["mode"];
	    }
	}
	export class FileOpenConfig {
	    defaultMode: string;
	    dirMode: string;
	    rules: FileOpenRule[];

	    static createFrom(source: any = {}) {
	        return new FileOpenConfig(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.defaultMode = source["defaultMode"];
	        this.dirMode = source["dirMode"];
	        this.rules = this.convertValues(source["rules"], FileOpenRule);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class Snippet {
	    title: string;
	    text: string;

	    static createFrom(source: any = {}) {
	        return new Snippet(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title = source["title"];
	        this.text = source["text"];
	    }
	}

}

export namespace terminal {

	export class BackendInfo {
	    kind: string;
	    label: string;
	    badge: string;
	    plainLabel: string;
	    supported: boolean;
	    available: boolean;
	    agyReady: boolean;
	    shellPath: string;
	    agyPath: string;
	    unavailableReason?: string;
	    agyError?: string;

	    static createFrom(source: any = {}) {
	        return new BackendInfo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.label = source["label"];
	        this.badge = source["badge"];
	        this.plainLabel = source["plainLabel"];
	        this.supported = source["supported"];
	        this.available = source["available"];
	        this.agyReady = source["agyReady"];
	        this.shellPath = source["shellPath"];
	        this.agyPath = source["agyPath"];
	        this.unavailableReason = source["unavailableReason"];
	        this.agyError = source["agyError"];
	    }
	}

}

export namespace usage {

	export class Bucket {
	    id: string;
	    name: string;
	    description: string;
	    window: string;
	    remainingFraction: number;
	    resetTime: string;

	    static createFrom(source: any = {}) {
	        return new Bucket(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.window = source["window"];
	        this.remainingFraction = source["remainingFraction"];
	        this.resetTime = source["resetTime"];
	    }
	}
	export class Group {
	    name: string;
	    description: string;
	    buckets: Bucket[];

	    static createFrom(source: any = {}) {
	        return new Group(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.description = source["description"];
	        this.buckets = this.convertValues(source["buckets"], Bucket);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Report {
	    description: string;
	    groups: Group[];
	    rawText: string;
	    fetchedAt: string;

	    static createFrom(source: any = {}) {
	        return new Report(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.description = source["description"];
	        this.groups = this.convertValues(source["groups"], Group);
	        this.rawText = source["rawText"];
	        this.fetchedAt = source["fetchedAt"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}
