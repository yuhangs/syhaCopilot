export namespace api {
	
	export class EmailTestResult {
	    success: boolean;
	    receive_ok: boolean;
	    send_ok: boolean;
	    receive_msg: string;
	    send_msg: string;
	
	    static createFrom(source: any = {}) {
	        return new EmailTestResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.receive_ok = source["receive_ok"];
	        this.send_ok = source["send_ok"];
	        this.receive_msg = source["receive_msg"];
	        this.send_msg = source["send_msg"];
	    }
	}
	export class TestConnectionResult {
	    success: boolean;
	    model_name: string;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new TestConnectionResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.model_name = source["model_name"];
	        this.message = source["message"];
	    }
	}

}

export namespace config {
	
	export class AgentConfig {
	    max_iterations: number;
	    max_tokens_per_session: number;
	    timeout_seconds: number;
	    repetition_limit: number;
	    temperature: number;
	    system_prompt: string;
	    return_intermediate_steps: boolean;
	    enable_multi_agent: boolean;
	    max_replan_rounds: number;
	    max_browser_iterations: number;
	    max_email_iterations: number;
	
	    static createFrom(source: any = {}) {
	        return new AgentConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.max_iterations = source["max_iterations"];
	        this.max_tokens_per_session = source["max_tokens_per_session"];
	        this.timeout_seconds = source["timeout_seconds"];
	        this.repetition_limit = source["repetition_limit"];
	        this.temperature = source["temperature"];
	        this.system_prompt = source["system_prompt"];
	        this.return_intermediate_steps = source["return_intermediate_steps"];
	        this.enable_multi_agent = source["enable_multi_agent"];
	        this.max_replan_rounds = source["max_replan_rounds"];
	        this.max_browser_iterations = source["max_browser_iterations"];
	        this.max_email_iterations = source["max_email_iterations"];
	    }
	}
	export class MCPServerConfig {
	    server_id: string;
	    server_name: string;
	    transport: string;
	    command?: string;
	    args?: string[];
	    url?: string;
	    headers?: Record<string, string>;
	    auto_start: boolean;
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MCPServerConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.server_id = source["server_id"];
	        this.server_name = source["server_name"];
	        this.transport = source["transport"];
	        this.command = source["command"];
	        this.args = source["args"];
	        this.url = source["url"];
	        this.headers = source["headers"];
	        this.auto_start = source["auto_start"];
	        this.enabled = source["enabled"];
	    }
	}
	export class EmailConfig {
	    enabled: boolean;
	    protocol: string;
	    receive_server: string;
	    receive_port: number;
	    receive_tls: boolean;
	    smtp_host: string;
	    smtp_port: number;
	    smtp_tls: boolean;
	    account: string;
	    password?: string;
	    require_auth: boolean;
	    require_receive_auth: boolean;
	    max_search_results: number;
	    email_test_passed?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new EmailConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.protocol = source["protocol"];
	        this.receive_server = source["receive_server"];
	        this.receive_port = source["receive_port"];
	        this.receive_tls = source["receive_tls"];
	        this.smtp_host = source["smtp_host"];
	        this.smtp_port = source["smtp_port"];
	        this.smtp_tls = source["smtp_tls"];
	        this.account = source["account"];
	        this.password = source["password"];
	        this.require_auth = source["require_auth"];
	        this.require_receive_auth = source["require_receive_auth"];
	        this.max_search_results = source["max_search_results"];
	        this.email_test_passed = source["email_test_passed"];
	    }
	}
	export class ProxyConfig {
	    enabled: boolean;
	    url: string;
	    username: string;
	    password: string;
	    no_proxy: string;
	    pip_mirror_url: string;
	    npm_registry_url: string;
	
	    static createFrom(source: any = {}) {
	        return new ProxyConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.url = source["url"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.no_proxy = source["no_proxy"];
	        this.pip_mirror_url = source["pip_mirror_url"];
	        this.npm_registry_url = source["npm_registry_url"];
	    }
	}
	export class UIConfig {
	    theme: string;
	    font_size: number;
	    sidebar_width: number;
	    panel_width: number;
	    code_line_wrap: boolean;
	    show_token_count: boolean;
	
	    static createFrom(source: any = {}) {
	        return new UIConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.theme = source["theme"];
	        this.font_size = source["font_size"];
	        this.sidebar_width = source["sidebar_width"];
	        this.panel_width = source["panel_width"];
	        this.code_line_wrap = source["code_line_wrap"];
	        this.show_token_count = source["show_token_count"];
	    }
	}
	export class ExecutionConfig {
	    cmd_timeout_seconds: number;
	    code_timeout_seconds: number;
	    max_output_bytes: number;
	    work_dir_base: string;
	    memory_limit_mb: number;
	    python_path?: string;
	    node_path?: string;
	    enable_browser: boolean;
	    browser_headless: boolean;
	    browser_timeout: number;
	    browser_login_timeout: number;
	
	    static createFrom(source: any = {}) {
	        return new ExecutionConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cmd_timeout_seconds = source["cmd_timeout_seconds"];
	        this.code_timeout_seconds = source["code_timeout_seconds"];
	        this.max_output_bytes = source["max_output_bytes"];
	        this.work_dir_base = source["work_dir_base"];
	        this.memory_limit_mb = source["memory_limit_mb"];
	        this.python_path = source["python_path"];
	        this.node_path = source["node_path"];
	        this.enable_browser = source["enable_browser"];
	        this.browser_headless = source["browser_headless"];
	        this.browser_timeout = source["browser_timeout"];
	        this.browser_login_timeout = source["browser_login_timeout"];
	    }
	}
	export class SecurityConfig {
	    enable_security_scan: boolean;
	    default_risk_level: string;
	    path_whitelist: string[];
	    path_blacklist: string[];
	    command_blacklist: string[];
	    package_whitelist: string[];
	    risk_overrides: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new SecurityConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enable_security_scan = source["enable_security_scan"];
	        this.default_risk_level = source["default_risk_level"];
	        this.path_whitelist = source["path_whitelist"];
	        this.path_blacklist = source["path_blacklist"];
	        this.command_blacklist = source["command_blacklist"];
	        this.package_whitelist = source["package_whitelist"];
	        this.risk_overrides = source["risk_overrides"];
	    }
	}
	export class ModelConfig {
	    id: string;
	    provider: string;
	    model: string;
	    base_url: string;
	    api_key?: string;
	    temperature: number;
	    max_tokens: number;
	    use_proxy: boolean;
	    gateway_url: string;
	    secret_key?: string;
	    gateway_model: string;
	    p13_account: string;
	    p13_password?: string;
	    biz_branch_code: string;
	
	    static createFrom(source: any = {}) {
	        return new ModelConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.provider = source["provider"];
	        this.model = source["model"];
	        this.base_url = source["base_url"];
	        this.api_key = source["api_key"];
	        this.temperature = source["temperature"];
	        this.max_tokens = source["max_tokens"];
	        this.use_proxy = source["use_proxy"];
	        this.gateway_url = source["gateway_url"];
	        this.secret_key = source["secret_key"];
	        this.gateway_model = source["gateway_model"];
	        this.p13_account = source["p13_account"];
	        this.p13_password = source["p13_password"];
	        this.biz_branch_code = source["biz_branch_code"];
	    }
	}
	export class Config {
	    models: ModelConfig[];
	    active_model_id: string;
	    agent: AgentConfig;
	    security: SecurityConfig;
	    execution: ExecutionConfig;
	    ui: UIConfig;
	    proxy: ProxyConfig;
	    email: EmailConfig;
	    mcp_servers: MCPServerConfig[];
	
	    static createFrom(source: any = {}) {
	        return new Config(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.models = this.convertValues(source["models"], ModelConfig);
	        this.active_model_id = source["active_model_id"];
	        this.agent = this.convertValues(source["agent"], AgentConfig);
	        this.security = this.convertValues(source["security"], SecurityConfig);
	        this.execution = this.convertValues(source["execution"], ExecutionConfig);
	        this.ui = this.convertValues(source["ui"], UIConfig);
	        this.proxy = this.convertValues(source["proxy"], ProxyConfig);
	        this.email = this.convertValues(source["email"], EmailConfig);
	        this.mcp_servers = this.convertValues(source["mcp_servers"], MCPServerConfig);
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

export namespace models {
	
	export class AgentDefinition {
	    agent_id: string;
	    agent_name: string;
	    agent_version: string;
	    agent_description: string;
	    agent_type: string;
	    model: string;
	    temperature: number;
	    max_tokens: number;
	    tools: string[];
	    input_variables: string[];
	    output_variables: string[];
	    prompt_template: string;
	    input_keys: string[];
	    output_keys: string[];
	    system_prompt: string;
	    max_iterations: number;
	    max_tokens_per_session: number;
	    timeout_seconds: number;
	    repetition_limit: number;
	    return_intermediate_steps: boolean;
	    enable_multi_agent: boolean;
	    status: string;
	    active: boolean;
	    auto_inject: boolean;
	    trigger_keywords: string[];
	    created_at: string;
	    updated_at: string;
	
	    static createFrom(source: any = {}) {
	        return new AgentDefinition(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.agent_id = source["agent_id"];
	        this.agent_name = source["agent_name"];
	        this.agent_version = source["agent_version"];
	        this.agent_description = source["agent_description"];
	        this.agent_type = source["agent_type"];
	        this.model = source["model"];
	        this.temperature = source["temperature"];
	        this.max_tokens = source["max_tokens"];
	        this.tools = source["tools"];
	        this.input_variables = source["input_variables"];
	        this.output_variables = source["output_variables"];
	        this.prompt_template = source["prompt_template"];
	        this.input_keys = source["input_keys"];
	        this.output_keys = source["output_keys"];
	        this.system_prompt = source["system_prompt"];
	        this.max_iterations = source["max_iterations"];
	        this.max_tokens_per_session = source["max_tokens_per_session"];
	        this.timeout_seconds = source["timeout_seconds"];
	        this.repetition_limit = source["repetition_limit"];
	        this.return_intermediate_steps = source["return_intermediate_steps"];
	        this.enable_multi_agent = source["enable_multi_agent"];
	        this.status = source["status"];
	        this.active = source["active"];
	        this.auto_inject = source["auto_inject"];
	        this.trigger_keywords = source["trigger_keywords"];
	        this.created_at = source["created_at"];
	        this.updated_at = source["updated_at"];
	    }
	}
	export class AgentSummary {
	    agent_id: string;
	    agent_name: string;
	    agent_version: string;
	    agent_description: string;
	    agent_type: string;
	    model: string;
	    status: string;
	    active: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AgentSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.agent_id = source["agent_id"];
	        this.agent_name = source["agent_name"];
	        this.agent_version = source["agent_version"];
	        this.agent_description = source["agent_description"];
	        this.agent_type = source["agent_type"];
	        this.model = source["model"];
	        this.status = source["status"];
	        this.active = source["active"];
	    }
	}
	export class Memory {
	    memory_id: string;
	    memory_type: string;
	    content: string;
	    content_embedding?: number[];
	    importance_score: number;
	    is_active: boolean;
	    // Go type: time
	    created_at: any;
	
	    static createFrom(source: any = {}) {
	        return new Memory(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.memory_id = source["memory_id"];
	        this.memory_type = source["memory_type"];
	        this.content = source["content"];
	        this.content_embedding = source["content_embedding"];
	        this.importance_score = source["importance_score"];
	        this.is_active = source["is_active"];
	        this.created_at = this.convertValues(source["created_at"], null);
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
	export class MemorySearchResult {
	    memory: Memory;
	    score: number;
	
	    static createFrom(source: any = {}) {
	        return new MemorySearchResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.memory = this.convertValues(source["memory"], Memory);
	        this.score = source["score"];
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
	export class Message {
	    message_id: string;
	    session_id: string;
	    role: string;
	    content: string;
	    tool_calls?: string;
	    token_count?: number;
	    trace_steps?: string;
	    reasoning?: string;
	    system_prompt?: string;
	    // Go type: time
	    created_at: any;
	
	    static createFrom(source: any = {}) {
	        return new Message(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.message_id = source["message_id"];
	        this.session_id = source["session_id"];
	        this.role = source["role"];
	        this.content = source["content"];
	        this.tool_calls = source["tool_calls"];
	        this.token_count = source["token_count"];
	        this.trace_steps = source["trace_steps"];
	        this.reasoning = source["reasoning"];
	        this.system_prompt = source["system_prompt"];
	        this.created_at = this.convertValues(source["created_at"], null);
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
	export class Session {
	    session_id: string;
	    title: string;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    updated_at: any;
	    is_archived: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Session(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.session_id = source["session_id"];
	        this.title = source["title"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.updated_at = this.convertValues(source["updated_at"], null);
	        this.is_archived = source["is_archived"];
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
	export class SessionSummary {
	    session_id: string;
	    title: string;
	    // Go type: time
	    updated_at: any;
	    message_count: number;
	    token_count: number;
	
	    static createFrom(source: any = {}) {
	        return new SessionSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.session_id = source["session_id"];
	        this.title = source["title"];
	        this.updated_at = this.convertValues(source["updated_at"], null);
	        this.message_count = source["message_count"];
	        this.token_count = source["token_count"];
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
	export class SkillDeps {
	    python_packages?: string[];
	    node_packages?: string[];
	    system_tools?: string[];
	
	    static createFrom(source: any = {}) {
	        return new SkillDeps(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.python_packages = source["python_packages"];
	        this.node_packages = source["node_packages"];
	        this.system_tools = source["system_tools"];
	    }
	}
	export class SkillExample {
	    input: string;
	    output: string;
	
	    static createFrom(source: any = {}) {
	        return new SkillExample(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.input = source["input"];
	        this.output = source["output"];
	    }
	}
	export class SkillParam {
	    name: string;
	    type: string;
	    description: string;
	    required: boolean;
	    default?: string;
	
	    static createFrom(source: any = {}) {
	        return new SkillParam(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.type = source["type"];
	        this.description = source["description"];
	        this.required = source["required"];
	        this.default = source["default"];
	    }
	}
	export class Skill {
	    skill_id: string;
	    skill_name: string;
	    skill_version: string;
	    skill_description: string;
	    skill_category: string;
	    skill_tags: string[];
	    skill_trigger_keywords: string[];
	    chain_type: string;
	    prompt_template: string;
	    input_variables: string[];
	    output_variables: string[];
	    skill_tools: string[];
	    input_keys: string[];
	    output_keys: string[];
	    skill_system_prompt: string;
	    skill_parameters: SkillParam[];
	    parameters_schema?: string;
	    skill_examples: SkillExample[];
	    skill_dependencies: SkillDeps;
	    usage_count: number;
	    success_rate: number;
	    skill_source: string;
	
	    static createFrom(source: any = {}) {
	        return new Skill(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.skill_id = source["skill_id"];
	        this.skill_name = source["skill_name"];
	        this.skill_version = source["skill_version"];
	        this.skill_description = source["skill_description"];
	        this.skill_category = source["skill_category"];
	        this.skill_tags = source["skill_tags"];
	        this.skill_trigger_keywords = source["skill_trigger_keywords"];
	        this.chain_type = source["chain_type"];
	        this.prompt_template = source["prompt_template"];
	        this.input_variables = source["input_variables"];
	        this.output_variables = source["output_variables"];
	        this.skill_tools = source["skill_tools"];
	        this.input_keys = source["input_keys"];
	        this.output_keys = source["output_keys"];
	        this.skill_system_prompt = source["skill_system_prompt"];
	        this.skill_parameters = this.convertValues(source["skill_parameters"], SkillParam);
	        this.parameters_schema = source["parameters_schema"];
	        this.skill_examples = this.convertValues(source["skill_examples"], SkillExample);
	        this.skill_dependencies = this.convertValues(source["skill_dependencies"], SkillDeps);
	        this.usage_count = source["usage_count"];
	        this.success_rate = source["success_rate"];
	        this.skill_source = source["skill_source"];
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
	
	
	
	export class SkillSummary {
	    skill_id: string;
	    skill_name: string;
	    skill_version: string;
	    skill_description: string;
	    skill_category: string;
	    chain_type: string;
	    skill_tags: string[];
	    skill_source: string;
	
	    static createFrom(source: any = {}) {
	        return new SkillSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.skill_id = source["skill_id"];
	        this.skill_name = source["skill_name"];
	        this.skill_version = source["skill_version"];
	        this.skill_description = source["skill_description"];
	        this.skill_category = source["skill_category"];
	        this.chain_type = source["chain_type"];
	        this.skill_tags = source["skill_tags"];
	        this.skill_source = source["skill_source"];
	    }
	}

}

