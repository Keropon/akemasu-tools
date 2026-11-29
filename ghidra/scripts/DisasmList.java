// DisasmList.java — dump raw disassembly of an address range.
// Usage: analyzeHeadless ... -postScript DisasmList.java <out.txt> <start_addr> <end_addr>
import ghidra.app.script.GhidraScript;
import ghidra.program.model.listing.Instruction;
import ghidra.program.model.address.Address;
import java.io.PrintWriter;

public class DisasmList extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        Address start = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(Long.decode(args[1]));
        Address end = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(Long.decode(args[2]));
        Instruction ins = currentProgram.getListing().getInstructionAt(start);
        int n = 0;
        while (ins != null && ins.getAddress().compareTo(end) <= 0 && n < 2000) {
            w.println(ins.getAddress() + ": " + ins.toString());
            ins = ins.getNext();
            n++;
        }
        w.close();
        println("disasm " + n + " insns -> " + args[0]);
    }
}
