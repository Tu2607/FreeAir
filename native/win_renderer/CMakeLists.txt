cmake_minimum_required(VERSION 3.24)
project(freeair_win_renderer LANGUAGES CXX)
set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

# Build the Microsoft C++ runtime into the DLL, so that a PC needs no installed
# runtime. Only C types cross the DLL boundary, and each side frees its own memory.
set(CMAKE_MSVC_RUNTIME_LIBRARY "MultiThreaded$<$<CONFIG:Debug>:Debug>")

if(MSVC)
  add_compile_options(/W4 /WX /external:W0)
else()
  add_compile_options(-Wall -Wextra -Werror)
endif()

add_library(annexb_splitter STATIC annexb_splitter.cpp)
target_include_directories(annexb_splitter PUBLIC ${CMAKE_CURRENT_SOURCE_DIR})
add_executable(annexb_splitter_test annexb_splitter_test.cpp)
target_link_libraries(annexb_splitter_test PRIVATE annexb_splitter)
enable_testing()
add_test(NAME annexb_splitter_test COMMAND annexb_splitter_test)

add_executable(hevc_pool_test hevc_pool_test.cpp hevc_pool.cpp)
add_test(NAME hevc_pool_test COMMAND hevc_pool_test)

if(WIN32)
  if(NOT FFMPEG_ROOT)
    message(FATAL_ERROR "Set -DFFMPEG_ROOT to a shared FFmpeg installation")
  endif()
  # CONFIGURE_DEPENDS writes these paths into VerifyGlobs.cmake. Convert
  # a single Windows path without treating the drive colon as a list separator.
  string(REPLACE "\\" "/" FFMPEG_ROOT "${FFMPEG_ROOT}")
  string(REGEX REPLACE "/+$" "" FFMPEG_ROOT "${FFMPEG_ROOT}")
  foreach(component avcodec avutil)
    if(NOT EXISTS "${FFMPEG_ROOT}/include/lib${component}/${component}.h")
      message(FATAL_ERROR "Missing lib${component} headers under FFMPEG_ROOT=${FFMPEG_ROOT}")
    endif()
    file(GLOB runtime CONFIGURE_DEPENDS "${FFMPEG_ROOT}/bin/${component}-*.dll")
    if(NOT runtime)
      message(FATAL_ERROR "Missing ${component} runtime DLL in ${FFMPEG_ROOT}/bin")
    endif()
    list(APPEND FFMPEG_DLLS ${runtime})
  endforeach()
  # Some shared avcodec builds import swresample.
  file(GLOB resample CONFIGURE_DEPENDS "${FFMPEG_ROOT}/bin/swresample-*.dll")
  list(APPEND FFMPEG_DLLS ${resample})
  add_library(win_renderer SHARED renderer_api.cpp d3d11_presenter.cpp hw_decoder.cpp hevc_pool.cpp)
  target_compile_definitions(win_renderer PRIVATE FA_RENDERER_EXPORTS _WIN32_WINNT=0x0A00 WINVER=0x0A00)
  target_include_directories(win_renderer SYSTEM PRIVATE "${FFMPEG_ROOT}/include")
  target_link_directories(win_renderer PRIVATE "${FFMPEG_ROOT}/lib")
  target_link_libraries(win_renderer PRIVATE avcodec avutil d3d11 dxgi user32)
  add_executable(renderer_smoke smoke_main.cpp)
  option(FA_POOL_TRACE "Report decoded P010 array dimensions" OFF)
  if(FA_POOL_TRACE)
    target_compile_definitions(win_renderer PRIVATE FA_POOL_TRACE)
  endif()
  target_compile_definitions(renderer_smoke PRIVATE _WIN32_WINNT=0x0A00 WINVER=0x0A00)
  set_target_properties(win_renderer PROPERTIES PREFIX "")
  target_link_libraries(renderer_smoke PRIVATE win_renderer user32 annexb_splitter)
  add_custom_command(TARGET renderer_smoke POST_BUILD
    COMMAND ${CMAKE_COMMAND} -E copy_if_different ${FFMPEG_DLLS} $<TARGET_FILE_DIR:renderer_smoke>
    VERBATIM)
  # Collect what the desktop app needs, for tools/package-windows.sh.
  install(TARGETS win_renderer RUNTIME DESTINATION .)
  install(FILES ${FFMPEG_DLLS} "${FFMPEG_ROOT}/LICENSE.txt" DESTINATION .)
endif()
