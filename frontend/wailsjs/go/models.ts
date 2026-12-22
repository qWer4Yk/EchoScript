export namespace main {
	
	export class Config {
	    saveDir: string;
	    language: string;
	    format: string;
	    model: string;
	    threads: number;
	    variant: string;
	    ollamaUrl: string;
	    ollamaModel: string;
	    ollamaAuto: boolean;
	    inboxDir: string;
	    inboxWatch: boolean;
	    baseName: string;
	    hookCmd: string;
	
	    static createFrom(source: any = {}) {
	        return new Config(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.saveDir = source["saveDir"];
	        this.language = source["language"];
	        this.format = source["format"];
	        this.model = source["model"];
	        this.threads = source["threads"];
	        this.variant = source["variant"];
	        this.ollamaUrl = source["ollamaUrl"];
	        this.ollamaModel = source["ollamaModel"];
	        this.ollamaAuto = source["ollamaAuto"];
	        this.inboxDir = source["inboxDir"];
	        this.inboxWatch = source["inboxWatch"];
	        this.baseName = source["baseName"];
	        this.hookCmd = source["hookCmd"];
	    }
	}
	export class ConvertedAudio {
	    id: string;
	    baseName: string;
	    fileName: string;
	    filePath: string;
	    sourceVideo: string;
	    date: string;
	    fileSize: number;
	    duration: string;
	    transcribed: boolean;
	    exists: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ConvertedAudio(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.baseName = source["baseName"];
	        this.fileName = source["fileName"];
	        this.filePath = source["filePath"];
	        this.sourceVideo = source["sourceVideo"];
	        this.date = source["date"];
	        this.fileSize = source["fileSize"];
	        this.duration = source["duration"];
	        this.transcribed = source["transcribed"];
	        this.exists = source["exists"];
	    }
	}
	export class EnvInfo {
	    whisperPath: string;
	    ffmpegPath: string;
	    models: string[];
	    os: string;
	    arch: string;
	
	    static createFrom(source: any = {}) {
	        return new EnvInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.whisperPath = source["whisperPath"];
	        this.ffmpegPath = source["ffmpegPath"];
	        this.models = source["models"];
	        this.os = source["os"];
	        this.arch = source["arch"];
	    }
	}
	export class HistoryEntry {
	    base: string;
	    date: string;
	    size: number;
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new HistoryEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.base = source["base"];
	        this.date = source["date"];
	        this.size = source["size"];
	        this.path = source["path"];
	    }
	}
	export class ModelInfo {
	    name: string;
	    path: string;
	    size: number;
	
	    static createFrom(source: any = {}) {
	        return new ModelInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.size = source["size"];
	    }
	}
	export class OllamaResult {
	    summary: string;
	    keywords: string[];
	
	    static createFrom(source: any = {}) {
	        return new OllamaResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.summary = source["summary"];
	        this.keywords = source["keywords"];
	    }
	}
	export class Segment {
	    startMs: number;
	    endMs: number;
	    text: string;
	    speaker: string;
	
	    static createFrom(source: any = {}) {
	        return new Segment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.startMs = source["startMs"];
	        this.endMs = source["endMs"];
	        this.text = source["text"];
	        this.speaker = source["speaker"];
	    }
	}
	export class SystemInfo {
	    cpuName: string;
	    threads: number;
	    ramGb: number;
	
	    static createFrom(source: any = {}) {
	        return new SystemInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cpuName = source["cpuName"];
	        this.threads = source["threads"];
	        this.ramGb = source["ramGb"];
	    }
	}
	export class TranscodeResult {
	    success: boolean;
	    inputPath: string;
	    outputPath: string;
	    fileName: string;
	    fileSize: number;
	    duration: string;
	
	    static createFrom(source: any = {}) {
	        return new TranscodeResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.inputPath = source["inputPath"];
	        this.outputPath = source["outputPath"];
	        this.fileName = source["fileName"];
	        this.fileSize = source["fileSize"];
	        this.duration = source["duration"];
	    }
	}
	export class TranscribeRequest {
	    path: string;
	    model: string;
	    language: string;
	    format: string;
	    translate: boolean;
	    baseName: string;
	
	    static createFrom(source: any = {}) {
	        return new TranscribeRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.model = source["model"];
	        this.language = source["language"];
	        this.format = source["format"];
	        this.translate = source["translate"];
	        this.baseName = source["baseName"];
	    }
	}
	export class TranscribeResult {
	    text: string;
	    segFile: string;
	    outFile: string;
	    base: string;
	    segs: Segment[];
	
	    static createFrom(source: any = {}) {
	        return new TranscribeResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text = source["text"];
	        this.segFile = source["segFile"];
	        this.outFile = source["outFile"];
	        this.base = source["base"];
	        this.segs = this.convertValues(source["segs"], Segment);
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

