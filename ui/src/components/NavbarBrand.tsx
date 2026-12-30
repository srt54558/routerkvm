import { cx } from "@/cva.config";
import LogoBlueIcon from "@assets/logo-blue.svg";
import LogoWhiteIcon from "@assets/logo-white.svg";
import usePhoneLayout from "@hooks/usePhoneLayout";

export function NavbarBrand() {
  const isPhone = usePhoneLayout();
  return (
    <div className={cx("shrink-0 select-none", isPhone && "w-6 overflow-hidden")}>
      <img src={LogoBlueIcon} alt="JetKVM" className="h-6 max-w-none dark:hidden" />
      <img src={LogoWhiteIcon} alt="JetKVM" className="hidden h-6 max-w-none dark:block" />
    </div>
  );
}
