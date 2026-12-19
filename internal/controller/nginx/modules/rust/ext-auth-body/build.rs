// Linker flags for symbols nginx resolves at load time; compiles src/shim.c.

use std::env;

fn main() {
    // On macOS, allow undefined dynamic_lookup for symbols that will be
    // resolved by NGINX at runtime when the module is loaded
    #[cfg(target_os = "macos")]
    {
        println!("cargo:rustc-cdylib-link-arg=-Wl,-undefined,dynamic_lookup");
    }

    // On Linux, allow undefined symbols
    #[cfg(target_os = "linux")]
    {
        println!("cargo:rustc-cdylib-link-arg=-Wl,--unresolved-symbols=ignore-all");
    }

    // Build shim.c against the nginx tree nginx-sys used (DEP_NGINX_INCLUDE).
    println!("cargo:rerun-if-changed=src/shim.c");
    println!("cargo:rerun-if-env-changed=DEP_NGINX_INCLUDE");
    let includes =
        env::var_os("DEP_NGINX_INCLUDE").expect("DEP_NGINX_INCLUDE not set by nginx-sys");
    let mut build = cc::Build::new();
    for dir in env::split_paths(&includes) {
        build.include(dir);
    }
    build.file("src/shim.c").compile("ext_auth_body_shim");
}
