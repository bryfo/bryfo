#include "include/bryfo_linux_webview/bryfo_linux_webview_plugin.h"

#include <flutter_linux/flutter_linux.h>
#include <gtk/gtk.h>

#include <cstring>
#include <string>

#if defined(HAVE_WEBKIT2GTK) && HAVE_WEBKIT2GTK
#include <webkit2/webkit2.h>
#endif

#define BRYFO_LINUX_WEBVIEW_PLUGIN(obj) \
  (G_TYPE_CHECK_INSTANCE_CAST((obj), bryfo_linux_webview_plugin_get_type(), \
                              BryfoLinuxWebviewPlugin))

struct _BryfoLinuxWebviewPlugin {
  GObject parent_instance;
};

G_DEFINE_TYPE(BryfoLinuxWebviewPlugin, bryfo_linux_webview_plugin,
              g_object_get_type())

#if defined(HAVE_WEBKIT2GTK) && HAVE_WEBKIT2GTK

namespace {

bool IsAllowedExternalUri(const char* uri) {
  if (uri == nullptr) {
    return false;
  }
  return g_str_has_prefix(uri, "http://") ||
         g_str_has_prefix(uri, "https://") ||
         g_str_has_prefix(uri, "mailto:");
}

std::string InjectColorSchemeMeta(const std::string& html, bool is_dark) {
  const char* scheme = is_dark ? "dark" : "light";
  const char* bg = is_dark ? "#141518" : "#FFFFFF";
  const char* fg = is_dark ? "#F3F4F6" : "#111827";
  std::string snippet =
      std::string("<meta name=\"color-scheme\" content=\"") + scheme +
      "\"><style>:root{color-scheme:" + scheme +
      ";}html,body{background-color:" + bg + ";color:" + fg +
      ";margin:0;padding:12px;}</style>";

  // Insert immediately after <head...> if present, otherwise prepend cleanly.
  const std::string lower_prefix = [&]() {
    gchar* down = g_ascii_strdown(html.c_str(), static_cast<gssize>(html.size()));
    std::string result(down ? down : "");
    g_free(down);
    return result;
  }();

  const std::size_t head_pos = lower_prefix.find("<head");
  if (head_pos != std::string::npos) {
    const std::size_t close_pos = lower_prefix.find('>', head_pos);
    if (close_pos != std::string::npos) {
      std::string out = html.substr(0, close_pos + 1);
      out += snippet;
      out += html.substr(close_pos + 1);
      return out;
    }
  }
  return snippet + html;
}

void OpenExternalIfAllowed(GtkWindow* parent, const char* uri) {
  if (!IsAllowedExternalUri(uri)) {
    return;
  }
  g_autoptr(GError) error = nullptr;
  if (!gtk_show_uri_on_window(parent, uri, GDK_CURRENT_TIME, &error)) {
    g_warning("bryfo_linux_webview: failed to open external URI: %s",
              error ? error->message : "unknown error");
  }
}

gboolean OnDecidePolicy(WebKitWebView* web_view,
                        WebKitPolicyDecision* decision,
                        WebKitPolicyDecisionType decision_type,
                        gpointer user_data) {
  GtkWindow* window = GTK_WINDOW(user_data);
  if (decision_type == WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION) {
    WebKitNavigationPolicyDecision* nav_decision =
        WEBKIT_NAVIGATION_POLICY_DECISION(decision);
    WebKitNavigationAction* action =
        webkit_navigation_policy_decision_get_navigation_action(nav_decision);
    WebKitNavigationType nav_type =
        webkit_navigation_action_get_navigation_type(action);
    WebKitURIRequest* request = webkit_navigation_action_get_request(action);
    const char* uri = request ? webkit_uri_request_get_uri(request) : nullptr;

    // Allow the initial load_html navigation (non-user-clicked).
    if (nav_type == WEBKIT_NAVIGATION_TYPE_OTHER &&
        !webkit_navigation_action_is_user_gesture(action)) {
      if (uri == nullptr || g_str_has_prefix(uri, "about:") ||
          g_str_has_prefix(uri, "http://") ||
          g_str_has_prefix(uri, "https://")) {
        return FALSE;
      }
      webkit_policy_decision_ignore(decision);
      return TRUE;
    }

    // Intercept user-initiated navigations: open http/https/mailto externally,
    // strictly block file://, javascript:, data:, and any other scheme.
    OpenExternalIfAllowed(window, uri);
    webkit_policy_decision_ignore(decision);
    return TRUE;
  }

  if (decision_type == WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) {
    WebKitNavigationPolicyDecision* nav_decision =
        WEBKIT_NAVIGATION_POLICY_DECISION(decision);
    WebKitNavigationAction* action =
        webkit_navigation_policy_decision_get_navigation_action(nav_decision);
    WebKitURIRequest* request = webkit_navigation_action_get_request(action);
    const char* uri = request ? webkit_uri_request_get_uri(request) : nullptr;
    OpenExternalIfAllowed(window, uri);
    webkit_policy_decision_ignore(decision);
    return TRUE;
  }

  return FALSE;
}

bool OpenSandboxedViewerWindow(const char* title,
                               const char* html,
                               const char* base_url,
                               bool is_dark) {
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_title(GTK_WINDOW(window),
                       (title && title[0] != '\0') ? title : "Bryfo");
  gtk_window_set_default_size(GTK_WINDOW(window), 920, 720);

  GtkWidget* web_view_widget = webkit_web_view_new();
  WebKitWebView* web_view = WEBKIT_WEB_VIEW(web_view_widget);

  WebKitSettings* settings = webkit_web_view_get_settings(web_view);
  webkit_settings_set_enable_javascript(settings, FALSE);
  webkit_settings_set_enable_javascript_markup(settings, FALSE);
  webkit_settings_set_enable_developer_extras(settings, FALSE);
  webkit_settings_set_enable_webgl(settings, FALSE);
  webkit_settings_set_enable_webaudio(settings, FALSE);
  webkit_settings_set_enable_media_stream(settings, FALSE);

  GdkRGBA bg;
  gdk_rgba_parse(&bg, is_dark ? "#141518" : "#FFFFFF");
  webkit_web_view_set_background_color(web_view, &bg);

  g_signal_connect(web_view, "decide-policy", G_CALLBACK(OnDecidePolicy),
                   window);

  gtk_container_add(GTK_CONTAINER(window), web_view_widget);

  const std::string themed_html =
      InjectColorSchemeMeta(html ? html : "", is_dark);
  const char* safe_base_uri =
      (base_url && base_url[0] != '\0' &&
       (g_str_has_prefix(base_url, "https://") ||
        g_str_has_prefix(base_url, "http://")))
          ? base_url
          : "about:blank";
  webkit_web_view_load_html(web_view, themed_html.c_str(), safe_base_uri);

  gtk_widget_show_all(window);
  return true;
}

}  // namespace

#endif  // HAVE_WEBKIT2GTK

static void bryfo_linux_webview_plugin_handle_method_call(
    BryfoLinuxWebviewPlugin* self,
    FlMethodCall* method_call) {
  (void)self;
  const gchar* method = fl_method_call_get_name(method_call);

  if (std::strcmp(method, "isAvailable") == 0) {
#if defined(HAVE_WEBKIT2GTK) && HAVE_WEBKIT2GTK
    g_autoptr(FlValue) result = fl_value_new_bool(TRUE);
#else
    g_autoptr(FlValue) result = fl_value_new_bool(FALSE);
#endif
    g_autoptr(FlMethodResponse) response =
        FL_METHOD_RESPONSE(fl_method_success_response_new(result));
    fl_method_call_respond(method_call, response, nullptr);
    return;
  }

  if (std::strcmp(method, "openHtmlViewer") == 0) {
#if defined(HAVE_WEBKIT2GTK) && HAVE_WEBKIT2GTK
    FlValue* args = fl_method_call_get_args(method_call);
    if (args == nullptr || fl_value_get_type(args) != FL_VALUE_TYPE_MAP) {
      g_autoptr(FlValue) result = fl_value_new_bool(FALSE);
      g_autoptr(FlMethodResponse) response =
          FL_METHOD_RESPONSE(fl_method_success_response_new(result));
      fl_method_call_respond(method_call, response, nullptr);
      return;
    }

    FlValue* title_val = fl_value_lookup_string(args, "title");
    FlValue* html_val = fl_value_lookup_string(args, "html");
    FlValue* base_val = fl_value_lookup_string(args, "baseUrl");
    FlValue* dark_val = fl_value_lookup_string(args, "isDark");

    const char* title =
        (title_val && fl_value_get_type(title_val) == FL_VALUE_TYPE_STRING)
            ? fl_value_get_string(title_val)
            : "Bryfo";
    const char* html =
        (html_val && fl_value_get_type(html_val) == FL_VALUE_TYPE_STRING)
            ? fl_value_get_string(html_val)
            : "";
    const char* base_url =
        (base_val && fl_value_get_type(base_val) == FL_VALUE_TYPE_STRING)
            ? fl_value_get_string(base_val)
            : "";
    const bool is_dark =
        (dark_val && fl_value_get_type(dark_val) == FL_VALUE_TYPE_BOOL)
            ? fl_value_get_bool(dark_val)
            : false;

    const bool ok = OpenSandboxedViewerWindow(title, html, base_url, is_dark);
    g_autoptr(FlValue) result = fl_value_new_bool(ok ? TRUE : FALSE);
#else
    g_autoptr(FlValue) result = fl_value_new_bool(FALSE);
#endif
    g_autoptr(FlMethodResponse) response =
        FL_METHOD_RESPONSE(fl_method_success_response_new(result));
    fl_method_call_respond(method_call, response, nullptr);
    return;
  }

  g_autoptr(FlMethodResponse) response =
      FL_METHOD_RESPONSE(fl_method_not_implemented_response_new());
  fl_method_call_respond(method_call, response, nullptr);
}

static void bryfo_linux_webview_plugin_dispose(GObject* object) {
  G_OBJECT_CLASS(bryfo_linux_webview_plugin_parent_class)->dispose(object);
}

static void bryfo_linux_webview_plugin_class_init(
    BryfoLinuxWebviewPluginClass* klass) {
  G_OBJECT_CLASS(klass)->dispose = bryfo_linux_webview_plugin_dispose;
}

static void bryfo_linux_webview_plugin_init(BryfoLinuxWebviewPlugin* self) {
  (void)self;
}

static void method_call_cb(FlMethodChannel* channel,
                           FlMethodCall* method_call,
                           gpointer user_data) {
  (void)channel;
  BryfoLinuxWebviewPlugin* plugin = BRYFO_LINUX_WEBVIEW_PLUGIN(user_data);
  bryfo_linux_webview_plugin_handle_method_call(plugin, method_call);
}

void bryfo_linux_webview_plugin_register_with_registrar(
    FlPluginRegistrar* registrar) {
  BryfoLinuxWebviewPlugin* plugin = BRYFO_LINUX_WEBVIEW_PLUGIN(
      g_object_new(bryfo_linux_webview_plugin_get_type(), nullptr));

  g_autoptr(FlStandardMethodCodec) codec = fl_standard_method_codec_new();
  g_autoptr(FlMethodChannel) channel =
      fl_method_channel_new(fl_plugin_registrar_get_messenger(registrar),
                            "dev.bryfo.linux_webview", FL_METHOD_CODEC(codec));
  fl_method_channel_set_method_call_handler(
      channel, method_call_cb, g_object_ref(plugin), g_object_unref);

  g_object_unref(plugin);
}
