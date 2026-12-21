export namespace engine {
	
	export class ConnectionInfo {
	    id: string;
	    state: string;
	    network: string;
	    inbound: string;
	    inbound_type: string;
	    source: string;
	    source_ip: string;
	    source_port: number;
	    destination: string;
	    destination_ip: string;
	    domain: string;
	    port: number;
	    protocol: string;
	    rule: string;
	    action: string;
	    outbound: string;
	    outbound_name: string;
	    outbound_type: string;
	    chain: string[];
	    chain_names: string[];
	    upload: number;
	    download: number;
	    created_at: number;
	    closed_at?: number;
	    duration_ms: number;
	    process?: string;
	
	    static createFrom(source: any = {}) {
	        return new ConnectionInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.state = source["state"];
	        this.network = source["network"];
	        this.inbound = source["inbound"];
	        this.inbound_type = source["inbound_type"];
	        this.source = source["source"];
	        this.source_ip = source["source_ip"];
	        this.source_port = source["source_port"];
	        this.destination = source["destination"];
	        this.destination_ip = source["destination_ip"];
	        this.domain = source["domain"];
	        this.port = source["port"];
	        this.protocol = source["protocol"];
	        this.rule = source["rule"];
	        this.action = source["action"];
	        this.outbound = source["outbound"];
	        this.outbound_name = source["outbound_name"];
	        this.outbound_type = source["outbound_type"];
	        this.chain = source["chain"];
	        this.chain_names = source["chain_names"];
	        this.upload = source["upload"];
	        this.download = source["download"];
	        this.created_at = source["created_at"];
	        this.closed_at = source["closed_at"];
	        this.duration_ms = source["duration_ms"];
	        this.process = source["process"];
	    }
	}
	export class ConnectionSnapshot {
	    active: ConnectionInfo[];
	    closed: ConnectionInfo[];
	
	    static createFrom(source: any = {}) {
	        return new ConnectionSnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.active = this.convertValues(source["active"], ConnectionInfo);
	        this.closed = this.convertValues(source["closed"], ConnectionInfo);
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
	export class LogEntry {
	    time: string;
	    level: string;
	    msg: string;
	
	    static createFrom(source: any = {}) {
	        return new LogEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.time = source["time"];
	        this.level = source["level"];
	        this.msg = source["msg"];
	    }
	}
	export class Profile {
	    id: string;
	    name: string;
	    type: string;
	    server: string;
	    port: number;
	    uuid?: string;
	    password?: string;
	    method?: string;
	    flow?: string;
	    alter_id?: number;
	    security?: string;
	    tls?: boolean;
	    sni?: string;
	    alpn?: string;
	    insecure?: boolean;
	    fingerprint?: string;
	    public_key?: string;
	    short_id?: string;
	    network?: string;
	    path?: string;
	    host?: string;
	    service_name?: string;
	    obfs_type?: string;
	    obfs_pass?: string;
	    congestion?: string;
	    udp_relay?: string;
	    multiplex?: boolean;
	    source?: string;
	
	    static createFrom(source: any = {}) {
	        return new Profile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.type = source["type"];
	        this.server = source["server"];
	        this.port = source["port"];
	        this.uuid = source["uuid"];
	        this.password = source["password"];
	        this.method = source["method"];
	        this.flow = source["flow"];
	        this.alter_id = source["alter_id"];
	        this.security = source["security"];
	        this.tls = source["tls"];
	        this.sni = source["sni"];
	        this.alpn = source["alpn"];
	        this.insecure = source["insecure"];
	        this.fingerprint = source["fingerprint"];
	        this.public_key = source["public_key"];
	        this.short_id = source["short_id"];
	        this.network = source["network"];
	        this.path = source["path"];
	        this.host = source["host"];
	        this.service_name = source["service_name"];
	        this.obfs_type = source["obfs_type"];
	        this.obfs_pass = source["obfs_pass"];
	        this.congestion = source["congestion"];
	        this.udp_relay = source["udp_relay"];
	        this.multiplex = source["multiplex"];
	        this.source = source["source"];
	    }
	}
	export class Settings {
	    listen_addr: string;
	    mode: string;
	    selected: string;
	    system_proxy: boolean;
	    git_proxy: boolean;
	    clash_api: boolean;
	    clash_api_addr: string;
	    clash_api_secret: string;
	    test_url: string;
	    speed_test_url: string;
	    delay_test_concurrency: number;
	    speed_test_concurrency: number;
	    auto_delay_interval: number;
	    log_level: string;
	    auto_start: boolean;
	    auto_launch: boolean;
	    silent_start: boolean;
	    hide_invalid: boolean;
	    sort_by: string;
	    auto_switch_best: boolean;
	    auto_switch_interval: number;
	    theme: string;
	    direct_domains: string[];
	    smart_route: boolean;
	    auto_check_update: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.listen_addr = source["listen_addr"];
	        this.mode = source["mode"];
	        this.selected = source["selected"];
	        this.system_proxy = source["system_proxy"];
	        this.git_proxy = source["git_proxy"];
	        this.clash_api = source["clash_api"];
	        this.clash_api_addr = source["clash_api_addr"];
	        this.clash_api_secret = source["clash_api_secret"];
	        this.test_url = source["test_url"];
	        this.speed_test_url = source["speed_test_url"];
	        this.delay_test_concurrency = source["delay_test_concurrency"];
	        this.speed_test_concurrency = source["speed_test_concurrency"];
	        this.auto_delay_interval = source["auto_delay_interval"];
	        this.log_level = source["log_level"];
	        this.auto_start = source["auto_start"];
	        this.auto_launch = source["auto_launch"];
	        this.silent_start = source["silent_start"];
	        this.hide_invalid = source["hide_invalid"];
	        this.sort_by = source["sort_by"];
	        this.auto_switch_best = source["auto_switch_best"];
	        this.auto_switch_interval = source["auto_switch_interval"];
	        this.theme = source["theme"];
	        this.direct_domains = source["direct_domains"];
	        this.smart_route = source["smart_route"];
	        this.auto_check_update = source["auto_check_update"];
	    }
	}
	export class TrafficStats {
	    up_total: number;
	    down_total: number;
	    up_rate: number;
	    down_rate: number;
	    connections: number;
	
	    static createFrom(source: any = {}) {
	        return new TrafficStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.up_total = source["up_total"];
	        this.down_total = source["down_total"];
	        this.up_rate = source["up_rate"];
	        this.down_rate = source["down_rate"];
	        this.connections = source["connections"];
	    }
	}
	export class Status {
	    running: boolean;
	    mode: string;
	    listen: string;
	    selected: string;
	    selected_name: string;
	    started_at: string;
	    traffic: TrafficStats;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.mode = source["mode"];
	        this.listen = source["listen"];
	        this.selected = source["selected"];
	        this.selected_name = source["selected_name"];
	        this.started_at = source["started_at"];
	        this.traffic = this.convertValues(source["traffic"], TrafficStats);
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
	export class TestResult {
	    id: string;
	    delay_ms: number;
	    delay_ewma?: number;
	    speed_bps: number;
	    speed_ewma?: number;
	    speed_tested_at?: number;
	    ok: boolean;
	    err?: string;
	    tested_at: number;
	
	    static createFrom(source: any = {}) {
	        return new TestResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.delay_ms = source["delay_ms"];
	        this.delay_ewma = source["delay_ewma"];
	        this.speed_bps = source["speed_bps"];
	        this.speed_ewma = source["speed_ewma"];
	        this.speed_tested_at = source["speed_tested_at"];
	        this.ok = source["ok"];
	        this.err = source["err"];
	        this.tested_at = source["tested_at"];
	    }
	}
	export class TestProgress {
	    mode: string;
	    total: number;
	    done: number;
	    ok: number;
	    failed: number;
	    speed_done: number;
	    speed_ok: number;
	    current: string;
	    running: boolean;
	    best_id: string;
	    best_delay: number;
	    best_speed: number;
	    results: TestResult[];
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new TestProgress(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.total = source["total"];
	        this.done = source["done"];
	        this.ok = source["ok"];
	        this.failed = source["failed"];
	        this.speed_done = source["speed_done"];
	        this.speed_ok = source["speed_ok"];
	        this.current = source["current"];
	        this.running = source["running"];
	        this.best_id = source["best_id"];
	        this.best_delay = source["best_delay"];
	        this.best_speed = source["best_speed"];
	        this.results = this.convertValues(source["results"], TestResult);
	        this.error = source["error"];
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
	
	
	export class ViewProfile {
	    id: string;
	    name: string;
	    type: string;
	    server: string;
	    port: number;
	    uuid?: string;
	    password?: string;
	    method?: string;
	    flow?: string;
	    alter_id?: number;
	    security?: string;
	    tls?: boolean;
	    sni?: string;
	    alpn?: string;
	    insecure?: boolean;
	    fingerprint?: string;
	    public_key?: string;
	    short_id?: string;
	    network?: string;
	    path?: string;
	    host?: string;
	    service_name?: string;
	    obfs_type?: string;
	    obfs_pass?: string;
	    congestion?: string;
	    udp_relay?: string;
	    multiplex?: boolean;
	    source?: string;
	    result: TestResult;
	
	    static createFrom(source: any = {}) {
	        return new ViewProfile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.type = source["type"];
	        this.server = source["server"];
	        this.port = source["port"];
	        this.uuid = source["uuid"];
	        this.password = source["password"];
	        this.method = source["method"];
	        this.flow = source["flow"];
	        this.alter_id = source["alter_id"];
	        this.security = source["security"];
	        this.tls = source["tls"];
	        this.sni = source["sni"];
	        this.alpn = source["alpn"];
	        this.insecure = source["insecure"];
	        this.fingerprint = source["fingerprint"];
	        this.public_key = source["public_key"];
	        this.short_id = source["short_id"];
	        this.network = source["network"];
	        this.path = source["path"];
	        this.host = source["host"];
	        this.service_name = source["service_name"];
	        this.obfs_type = source["obfs_type"];
	        this.obfs_pass = source["obfs_pass"];
	        this.congestion = source["congestion"];
	        this.udp_relay = source["udp_relay"];
	        this.multiplex = source["multiplex"];
	        this.source = source["source"];
	        this.result = this.convertValues(source["result"], TestResult);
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
	
	export class State {
	    status: engine.Status;
	    profiles: engine.ViewProfile[];
	    settings: engine.Settings;
	    version: string;
	    core_version: string;
	    data_dir: string;
	    sys_proxy: boolean;
	    git_proxy: boolean;
	    git_proxy_url: string;
	    total: number;
	    test: engine.TestProgress;
	
	    static createFrom(source: any = {}) {
	        return new State(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = this.convertValues(source["status"], engine.Status);
	        this.profiles = this.convertValues(source["profiles"], engine.ViewProfile);
	        this.settings = this.convertValues(source["settings"], engine.Settings);
	        this.version = source["version"];
	        this.core_version = source["core_version"];
	        this.data_dir = source["data_dir"];
	        this.sys_proxy = source["sys_proxy"];
	        this.git_proxy = source["git_proxy"];
	        this.git_proxy_url = source["git_proxy_url"];
	        this.total = source["total"];
	        this.test = this.convertValues(source["test"], engine.TestProgress);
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
	export class UpdateState {
	    current_version: string;
	    latest_version: string;
	    has_update: boolean;
	    checking: boolean;
	    downloading: boolean;
	    downloaded: boolean;
	    progress: number;
	    downloaded_bytes: number;
	    total_bytes: number;
	    notes: string;
	    published_at: string;
	    release_url: string;
	    download_url: string;
	    sha256: string;
	    error: string;
	    checked_at: number;
	
	    static createFrom(source: any = {}) {
	        return new UpdateState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.current_version = source["current_version"];
	        this.latest_version = source["latest_version"];
	        this.has_update = source["has_update"];
	        this.checking = source["checking"];
	        this.downloading = source["downloading"];
	        this.downloaded = source["downloaded"];
	        this.progress = source["progress"];
	        this.downloaded_bytes = source["downloaded_bytes"];
	        this.total_bytes = source["total_bytes"];
	        this.notes = source["notes"];
	        this.published_at = source["published_at"];
	        this.release_url = source["release_url"];
	        this.download_url = source["download_url"];
	        this.sha256 = source["sha256"];
	        this.error = source["error"];
	        this.checked_at = source["checked_at"];
	    }
	}

}

