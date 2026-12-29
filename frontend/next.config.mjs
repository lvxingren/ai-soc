/** @type {import('next').NextConfig} */
const nextConfig = {
  // 纯静态 SPA：产物经 scripts/build-spa.sh 内嵌进 Go 二进制（单二进制部署，照 easm 惯例）。
  output: 'export',
  basePath: '/next',
  trailingSlash: true,
  images: { unoptimized: true },
  reactStrictMode: true,
};

export default nextConfig;