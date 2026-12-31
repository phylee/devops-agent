# Source from the repository root before building the desktop client.
default_release=$(cat VERSION)
version_pattern='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
build_pattern='^[1-9][0-9]*$'
if [[ "$default_release" != *+* || ! ${default_release%+*} =~ $version_pattern || ! ${default_release#*+} =~ $build_pattern ]]; then
  echo 'VERSION 文件格式应为 主版本.次版本.修订号+构建号' >&2
  exit 1
fi
VERSION=${VERSION-${default_release%+*}}
BUILD_NUMBER=${BUILD_NUMBER-${default_release#*+}}
if [[ ! $VERSION =~ $version_pattern ]]; then
  echo 'VERSION 必须为三段数字，例如 1.2.3' >&2
  exit 1
fi
if [[ ! $BUILD_NUMBER =~ $build_pattern ]]; then
  echo 'BUILD_NUMBER 必须为不带前导零的正整数' >&2
  exit 1
fi
version_ldflags="-X main.buildRelease=$VERSION+$BUILD_NUMBER"
echo "DevOps Agent $VERSION ($BUILD_NUMBER)"
