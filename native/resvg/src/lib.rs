use std::ffi::c_void;
#[cfg(windows)]
use std::os::windows::fs::OpenOptionsExt;
use std::path::Path;
use std::slice;

use resvg::tiny_skia;
use resvg::usvg;

pub struct Context {
    font_resolver: usvg::FontdbResolver,
    default_family: String,
    // Dropped after the resolver and its shared mappings.
    #[cfg(windows)]
    _font_files: Vec<std::fs::File>,
}

// usvg copies a File source in full for every SVG. Share the mapping of each
// explicitly requested core font, including all faces in a TrueType collection.
#[cfg(windows)]
fn load_shared_font(db: &mut usvg::fontdb::Database, path: &Path) -> Result<std::fs::File, String> {
    const FILE_SHARE_READ: u32 = 1;
    const FILE_SHARE_DELETE: u32 = 4;
    let open = |share| {
        std::fs::File::options()
            .read(true)
            .share_mode(share)
            .open(path)
            .map_err(|e| format!("open font {}: {e}", path.display()))
    };
    // Keep the path stable only while fontdb reopens it for mapping. After
    // that Windows can rename or replace the file, including during updates.
    let _loading = open(FILE_SHARE_READ)?;
    let guard = open(FILE_SHARE_READ | FILE_SHARE_DELETE)?;
    db.load_font_file(path)
        .map_err(|e| format!("load font {}: {e}", path.display()))?;
    let id = db.faces().find_map(|face| match &face.source {
        usvg::fontdb::Source::File(file) if file == path => Some(face.id),
        _ => None,
    });
    if let Some(id) = id {
        // SAFETY: guard prevents in-place writes until the resolver drops.
        unsafe { db.make_shared_face_data(id) }
            .ok_or_else(|| format!("map font {}", path.display()))?;
    }
    Ok(guard)
}

fn write_error(err_buf: *mut u8, err_cap: usize, msg: &str) {
    if err_buf.is_null() || err_cap == 0 {
        return;
    }
    let bytes = msg.as_bytes();
    let n = bytes.len().min(err_cap - 1);
    unsafe {
        std::ptr::copy_nonoverlapping(bytes.as_ptr(), err_buf, n);
        *err_buf.add(n) = 0;
    }
}

/// Creates a resvg rendering context with the specified font files (NUL-separated UTF-8 paths)
/// and default font family. If `load_system != 0`, system fonts are also indexed.
#[no_mangle]
pub extern "C" fn td_resvg_create(
    font_paths_ptr: *const u8,
    font_paths_len: usize,
    default_family_ptr: *const u8,
    default_family_len: usize,
    load_system: u32,
    err_buf: *mut u8,
    err_cap: usize,
) -> *mut c_void {
    let result = std::panic::catch_unwind(|| -> Result<*mut c_void, String> {
        let mut db = usvg::fontdb::Database::new();
        if load_system != 0 {
            db.load_system_fonts();
        }
        #[cfg(windows)]
        let mut font_files = Vec::new();
        if !font_paths_ptr.is_null() && font_paths_len > 0 {
            let raw = unsafe { slice::from_raw_parts(font_paths_ptr, font_paths_len) };
            let text = std::str::from_utf8(raw).map_err(|e| format!("invalid font paths: {e}"))?;
            for path in text.split('\0').filter(|s| !s.is_empty()) {
                if Path::new(path).is_file() {
                    #[cfg(windows)]
                    font_files.push(load_shared_font(&mut db, Path::new(path))?);
                    #[cfg(not(windows))]
                    db.load_font_file(path)
                        .map_err(|e| format!("load font {path}: {e}"))?;
                }
            }
        }
        let default_family = if !default_family_ptr.is_null() && default_family_len > 0 {
            let raw = unsafe { slice::from_raw_parts(default_family_ptr, default_family_len) };
            std::str::from_utf8(raw)
                .map_err(|e| format!("invalid family: {e}"))?
                .to_string()
        } else {
            "Yu Gothic".to_string()
        };
        db.set_sans_serif_family(&default_family);
        db.set_monospace_family("Consolas");
        let ctx = Box::new(Context {
            font_resolver: usvg::FontdbResolver::new(move || db),
            default_family,
            #[cfg(windows)]
            _font_files: font_files,
        });
        Ok(Box::into_raw(ctx) as *mut c_void)
    });
    match result {
        Ok(Ok(ptr)) => ptr,
        Ok(Err(msg)) => {
            write_error(err_buf, err_cap, &msg);
            std::ptr::null_mut()
        }
        Err(_) => {
            write_error(err_buf, err_cap, "panic in td_resvg_create");
            std::ptr::null_mut()
        }
    }
}

/// Renders an SVG document into a caller-provided RGBA buffer (`width * height * 4` bytes).
/// Returns 0 on success, non-zero on error.
#[no_mangle]
pub extern "C" fn td_resvg_render(
    ctx_ptr: *const c_void,
    svg_ptr: *const u8,
    svg_len: usize,
    width: u32,
    height: u32,
    out_rgba: *mut u8,
    out_len: usize,
    err_buf: *mut u8,
    err_cap: usize,
) -> i32 {
    if ctx_ptr.is_null() || svg_ptr.is_null() || out_rgba.is_null() {
        write_error(err_buf, err_cap, "null pointer argument");
        return 1;
    }
    let expected = (width as usize)
        .checked_mul(height as usize)
        .and_then(|n| n.checked_mul(4));
    if expected != Some(out_len) || width == 0 || height == 0 {
        write_error(err_buf, err_cap, "invalid output buffer dimensions");
        return 2;
    }
    let result = std::panic::catch_unwind(|| -> Result<(), String> {
        let ctx = unsafe { &*(ctx_ptr as *const Context) };
        let svg_data = unsafe { slice::from_raw_parts(svg_ptr, svg_len) };
        let out_slice = unsafe { slice::from_raw_parts_mut(out_rgba, out_len) };

        let mut opt = usvg::Options {
            font_family: ctx.default_family.clone(),
            ..usvg::Options::default()
        };
        opt.default_size = usvg::Size::from_wh(width as f32, height as f32)
            .ok_or_else(|| "invalid default size".to_string())?;
        let resolvers = usvg::Resolvers {
            font: &ctx.font_resolver,
            ..usvg::Resolvers::default()
        };

        let tree = usvg::Tree::from_data(svg_data, &opt, &resolvers)
            .map_err(|e| format!("parse SVG: {e}"))?;
        let size = tree.size();
        if size.width().round() as u32 != width || size.height().round() as u32 != height {
            return Err(format!(
                "SVG size {}x{} does not match expected {}x{}",
                size.width(),
                size.height(),
                width,
                height
            ));
        }

        // The widget reuses its last frame. Reject invalid input before clearing it.
        out_slice.fill(0);
        let mut pixmap = tiny_skia::PixmapMut::from_bytes(out_slice, width, height)
            .ok_or_else(|| "create pixmap failed".to_string())?;
        resvg::render(&tree, tiny_skia::Transform::identity(), &mut pixmap);

        // Convert premultiplied RGBA (tiny-skia) to straight RGBA (Go image.RGBA) for translucent pixels.
        for px in out_slice.chunks_exact_mut(4) {
            let a = px[3];
            if a > 0 && a < 255 {
                let af = a as u32;
                px[0] = ((px[0] as u32 * 255 + af / 2) / af).min(255) as u8;
                px[1] = ((px[1] as u32 * 255 + af / 2) / af).min(255) as u8;
                px[2] = ((px[2] as u32 * 255 + af / 2) / af).min(255) as u8;
            }
        }
        Ok(())
    });
    match result {
        Ok(Ok(())) => 0,
        Ok(Err(msg)) => {
            write_error(err_buf, err_cap, &msg);
            3
        }
        Err(_) => {
            write_error(err_buf, err_cap, "panic in td_resvg_render");
            4
        }
    }
}

/// Measures the rendered advance width (in px * 1000, i.e., millipixels) of a single-line text
/// string using the loaded resvg font database. Returns negative on error.
#[no_mangle]
pub extern "C" fn td_resvg_measure_text(
    ctx_ptr: *const c_void,
    family_ptr: *const u8,
    family_len: usize,
    weight: u16,
    font_size_milli: u32,
    text_ptr: *const u8,
    text_len: usize,
) -> i64 {
    if ctx_ptr.is_null() || text_ptr.is_null() {
        return -1;
    }
    if text_len == 0 {
        return 0;
    }
    let result = std::panic::catch_unwind(|| -> Result<i64, ()> {
        let ctx = unsafe { &*(ctx_ptr as *const Context) };
        let text = std::str::from_utf8(unsafe { slice::from_raw_parts(text_ptr, text_len) })
            .map_err(|_| ())?;
        let family = if !family_ptr.is_null() && family_len > 0 {
            std::str::from_utf8(unsafe { slice::from_raw_parts(family_ptr, family_len) })
                .unwrap_or(&ctx.default_family)
        } else {
            &ctx.default_family
        };
        let font_size = (font_size_milli as f32) / 1000.0;
        let escaped = text
            .replace('&', "&amp;")
            .replace('<', "&lt;")
            .replace('>', "&gt;")
            .replace('"', "&quot;");
        let svg = format!(
            "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"4000\" height=\"200\"><text x=\"0\" y=\"100\" font-family=\"{family}\" font-weight=\"{weight}\" font-size=\"{font_size}\">{escaped}</text></svg>"
        );
        let opt = usvg::Options {
            font_family: ctx.default_family.clone(),
            ..usvg::Options::default()
        };
        let resolvers = usvg::Resolvers {
            font: &ctx.font_resolver,
            ..usvg::Resolvers::default()
        };
        let tree = usvg::Tree::from_data(svg.as_bytes(), &opt, &resolvers).map_err(|_| ())?;
        let right = tree.root().bounding_box().map(|r| r.right()).unwrap_or(0.0);
        Ok((right.max(0.0) * 1000.0).round() as i64)
    });
    match result {
        Ok(Ok(w)) => w,
        _ => -1,
    }
}

#[no_mangle]
pub extern "C" fn td_resvg_destroy(ctx_ptr: *mut c_void) {
    if !ctx_ptr.is_null() {
        let _ = std::panic::catch_unwind(|| unsafe {
            drop(Box::from_raw(ctx_ptr as *mut Context));
        });
    }
}
