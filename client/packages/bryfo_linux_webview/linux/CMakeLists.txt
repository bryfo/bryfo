cmake_minimum_required(VERSION 3.10)

set(PROJECT_NAME "bryfo_linux_webview")
project(${PROJECT_NAME} LANGUAGES CXX)

set(PLUGIN_NAME "bryfo_linux_webview_plugin")

add_library(${PLUGIN_NAME} SHARED
  "bryfo_linux_webview_plugin.cc"
)

apply_standard_settings(${PLUGIN_NAME})

set_target_properties(${PLUGIN_NAME} PROPERTIES
  CXX_VISIBILITY_PRESET hidden
)
target_compile_definitions(${PLUGIN_NAME} PRIVATE FLUTTER_PLUGIN_IMPL)

target_include_directories(${PLUGIN_NAME} INTERFACE
  "${CMAKE_CURRENT_SOURCE_DIR}/include"
)

target_link_libraries(${PLUGIN_NAME} PRIVATE flutter)
target_link_libraries(${PLUGIN_NAME} PRIVATE PkgConfig::GTK)

# Optional WebKitGTK 4.1 detection so minimal environments without webkit2gtk
# headers still compile cleanly and report isAvailable() == false at runtime.
find_package(PkgConfig REQUIRED)
pkg_check_modules(WEBKIT2GTK IMPORTED_TARGET webkit2gtk-4.1)

if(WEBKIT2GTK_FOUND)
  target_compile_definitions(${PLUGIN_NAME} PRIVATE HAVE_WEBKIT2GTK=1)
  target_link_libraries(${PLUGIN_NAME} PRIVATE PkgConfig::WEBKIT2GTK)
  message(STATUS "bryfo_linux_webview: WebKitGTK 4.1 enabled (${WEBKIT2GTK_VERSION})")
else()
  target_compile_definitions(${PLUGIN_NAME} PRIVATE HAVE_WEBKIT2GTK=0)
  message(WARNING "bryfo_linux_webview: webkit2gtk-4.1 not found; compiling stub (isAvailable() == false)")
endif()

set(bryfo_linux_webview_bundled_libraries
  ""
  PARENT_SCOPE
)
